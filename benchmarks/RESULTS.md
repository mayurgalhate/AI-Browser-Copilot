# AI Browser Copilot — Load Testing & Performance Benchmark Results

This document records the measured performance, concurrency limits, resource utilization, and architectural bottlenecks of **AI Browser Copilot** on branch `feat/performance-benchmarks`.

All mock-LLM benchmarks ran against an isolated Docker Compose stack (`benchmarks/docker-compose.bench.yml`) so production defaults in `docker-compose.yml` remain untouched. A separate small-scale live Groq benchmark ran against the standard backend (`:8080`) within free-tier limits.

---

## 1. Test Environment & Configuration

### Host Hardware
- **OS / Hypervisor:** Docker Desktop on Windows (x86_64)
- **CPU:** `Intel(R) Core(TM) i7-14650HX` (24 logical CPUs exposed to Docker)
- **Docker Memory Limit:** `11.5 GiB` (`12,346,081,280` bytes via `docker info`)

### Isolated Benchmark Stack (`benchmarks/docker-compose.bench.yml`)
- **`copilot_backend_bench`** (`:18080`): Go backend with `RATE_LIMIT_RPM=100000` (capacity testing), `MOCK_LLM` OpenAI-compatible endpoint, `DB_MAX_OPEN_CONNS=25`, `DB_MAX_IDLE_CONNS=10`.
- **`copilot_mockllm`** (`:18081`): Standalone Go OpenAI-compatible SSE & JSON server (`MOCK_TTFT_MS=20`, `MOCK_CHUNK_MS=5`, 4 chunks per streamed response).
- **`copilot_postgres_bench`**: `pgvector/pgvector:pg16`.
- **`copilot_redis_bench`**: `redis:7-alpine`.
- **Load Generator:** `grafana/k6` Docker container reaching the host via `host.docker.internal`.

### Measurement Boundaries
- **Client-side TTFT (`client_ttft_from_send_ms`):** Measured in k6 from `ws.send(JSON.stringify(chatPayload))` to receipt of the first `stream_delta` WebSocket frame. Includes WebSocket round-trip, Redis history load, pgvector RAG retrieval, prompt construction, and mock LLM TTFT (`20ms`).
- **Server-side TTFT (`llm.avg_ttft_ms`):** Measured in Go (`backend/internal/observability/metrics.go`) from request acceptance to the first user-visible delta emitted to the client.
- **Mock vs. Live:** Mock-LLM tests measure Go backend, WebSocket hub, Redis, and PostgreSQL/pgvector overhead under controlled `20ms` TTFT / `~40ms` total LLM latency. They do **not** represent upstream LLM provider throughput or rate limits.

---

## 2. Go Micro-Benchmarks (RAG & Embedding Hot Path)

Command:
```powershell
docker run --rm --add-host=host.docker.internal:host-gateway `
  -v "${PWD}\backend:/app" -v "${env:USERPROFILE}\go\pkg\mod:/go/pkg/mod" `
  -w /app golang:latest go test -run=^$ -bench=. -benchmem ./internal/agent/
```

| Benchmark | Iterations | Latency (ns/op) | Memory (B/op) | Allocs/op |
| --- | ---: | ---: | ---: | ---: |
| `BenchmarkChunkText-24` | 12,972,849 | 91.19 ns | 192 B | 2 |
| `BenchmarkDeterministicEmbedding-24` | 92,856 | 12,761 ns (~12.8 µs) | 6,400 B | 3 |
| `BenchmarkSearchRelevantPages_Postgres-24` | 368 | 2,967,576 ns (~2.97 ms) | 33,341 B | 183 |

**Takeaway:** Text chunking and deterministic embedding generation take microseconds; actual RAG query cost (~2.97 ms) is dominated by the PostgreSQL pgvector round-trip and row scanning.

---

## 3. Scenario A — REST API Baseline (`rest_baseline.js`)

Workload: 25 VUs over 28s hitting `/health`, `/ready`, and `POST /remember` (document indexing + transactional pgvector upsert).

Command:
```powershell
Get-Content benchmarks/k6/rest_baseline.js | docker run --rm -i --add-host=host.docker.internal:host-gateway grafana/k6 run --summary-trend-stats="avg,min,med,max,p(90),p(95),p(99)" -
```

### Results (Run 1 & Run 2 Repeated)
| Metric | Run 1 | Run 2 (Repeated) | Threshold |
| --- | ---: | ---: | --- |
| Total HTTP Requests | 81,873 (2,923.44/s) | 76,539 (2,733.09/s) | — |
| Unexpected Error Rate | 0.00% | 0.00% | `< 1%` (PASS) |
| `/health` P50 / P95 / P99 | 1.53 ms / 2.83 ms / — | 1.56 ms / 2.61 ms / 3.73 ms | P95 `< 50 ms` (PASS) |
| `/ready` P50 / P95 / P99 | 1.91 ms / 4.08 ms / — | 1.93 ms / 3.64 ms / 8.49 ms | P95 `< 100 ms` (PASS) |
| `/remember` P50 / P95 / P99 | 9.13 ms / 19.70 ms / — | 10.13 ms / 23.32 ms / 31.52 ms | — |

### Runtime & Container Footprint After Run 1
- **Go Runtime:** `7` goroutines, `7.31 MiB` heap alloc, `37.27 MiB` sys, `1242` GCs (`748.62 ms` total pause).
- **Pools:** Postgres `open=10, idle=10, wait_count=0`; Redis `total=10, idle=10, hits=27,282, timeouts=0`.
- **Docker Stats:** `copilot_backend_bench` `0.07% CPU / 21.61 MiB`; `copilot_postgres_bench` `0.24% CPU / 200.7 MiB`; `copilot_redis_bench` `0.44% CPU / 4.172 MiB`.

---

## 4. Scenario B — End-to-End RAG + Ask Chat (`rag_retrieval.js`)

Workload: 20 VUs over 28.2s performing Ask-mode WebSocket Q&A backed by pgvector retrieval and Mock LLM.

| Metric | Measured |
| --- | ---: |
| Completed Iterations | 5,948 (211.27 req/s) |
| HTTP/WS Failure Rate | 0.00% |
| `rag_ask_chat_ms` P50 / P95 / P99 | 47.62 ms / 49.80 ms / 50.80 ms |
| Server `rag.avg_latency_ms` | 0.747 ms (5,948 queries, 0 errors) |
| Server `llm.avg_latency_ms` | 43.57 ms (5,948 requests, 0 errors) |
| Go Runtime & Pools | `11` goroutines, `7.30 MiB` heap, Postgres `wait_count=0`, Redis `hits=45,121, timeouts=0` |

---

## 5. Scenario C1 — Idle WebSocket Connection Capacity (`ws_idle_capacity.js`)

Workload: Progressive concurrency (`100`, `500`, `1,000` VUs) opening WebSocket connections and holding them idle to isolate connection-fanout capacity from LLM/DB load.

| Concurrency (VUs) | Successful / Total | Error Rate | Connect P50 | Connect P95 | Connect P99 | Threshold (`< 5%`) |
| ---: | ---: | ---: | ---: | ---: | ---: | --- |
| 100 | 200 / 200 | 0.00% | 35.00 ms | 84.99 ms | 105.13 ms | PASS |
| 500 | 1,000 / 1,046 | 4.39% | 80.00 ms | 279.00 ms | 316.00 ms | PASS |
| 1,000 | 2,000 / 6,334 | 68.42% | 287.00 ms | 887.05 ms | 907.00 ms | FAIL (Stopped) |

**Bottleneck:** At 1,000 concurrent VUs, Windows Docker Desktop NAT (`host.docker.internal`) port-forwarding and ephemeral socket backlog saturated (`68.42%` handshake failures), so progressive scaling stopped here.

---

## 6. Scenario C2 — Active Streaming & Cancellation (`ws_active_streaming.js`)

Workload: Progressive concurrency (`10`, `50`, `100` VUs) opening a new WebSocket connection per iteration, streaming Ask-mode deltas from Mock LLM, and cancelling 20% of streams mid-flight (`ws_cancel_ms`).

| Concurrency (VUs) | Sessions (Rate) | Unexpected Error Rate | Client TTFT P50 / P95 / P99 | Stream Total P50 / P95 / P99 | Cancel P50 / P95 | Threshold (`< 2%`) |
| ---: | ---: | ---: | ---: | ---: | ---: | --- |
| 10 (Run 1) | 3,181 (138.30/s) | 0.00% | 24 ms / 30 ms / 31 ms | 45 ms / 51 ms / 52 ms | 2 ms / 6 ms | PASS |
| 10 (Run 2) | 3,096 (134.39/s) | 0.00% | 25 ms / 31 ms / 33 ms | 46 ms / 52 ms / 54 ms | 2 ms / 6 ms | PASS |
| 50 | 11,176 (485.91/s) | 15.68% | 25 ms / 34 ms / 38 ms | 46 ms / 55 ms / 59 ms | 2 ms / 9 ms | FAIL (WS 101) |
| 100 | 5,477 (238.09/s) | 87.29% | 29 ms / 38 ms / 44 ms | 47 ms / 55 ms / 58 ms | 6 ms / 10.59 ms | FAIL (Stopped) |

### Server Metrics & Docker Stats After Scenario C2
- **Server `/metrics`:** `llm.avg_ttft_ms = 20.95 ms` (`10,674` samples), `llm.avg_latency_ms = 37.45 ms`, `rag.avg_latency_ms = 1.51 ms`, `goroutines = 608`, `heap_alloc_mb = 26.55 MiB`, Postgres `wait_count = 0`, Redis `hits = 79,766, timeouts = 0`.
- **Docker Stats:** `copilot_backend_bench` `0.03% CPU / 78.34 MiB`; `copilot_postgres_bench` `0.12% CPU / 243.9 MiB`; `copilot_redis_bench` `0.35% CPU / 8.07 MiB`; `copilot_mockllm` `0.00% CPU / 138.1 MiB`.

**Bottleneck:** In `ws_active_streaming.js`, each VU opens and closes a fresh WebSocket connection on every iteration (~485 new TCP handshakes/sec at 50 VUs). After ~10,000 short-lived connections in 16 seconds, Docker Desktop NAT / ephemeral TCP ports exhausted, causing `ws 101` handshake errors while all connected streams continued completing with `25–29 ms` median TTFT. Real Chrome extension clients maintain **long-lived** WebSocket connections rather than reconnecting per message.

---

## 7. Scenario D — Production Rate Limiting Verification (`rate_limit.js`)

Workload: 25 rapid `POST /remember` requests against `copilot_backend_bench` configured with `BENCH_RATE_LIMIT_RPM=60`, rotating `session_id` on every request (`bypass_attempt_0..24`).

| Metric | Measured |
| --- | ---: |
| Allowed (`200 OK`) | 15 |
| Rate-Limited (`429 Too Many Requests`) | 10 (40.00%) |
| Unexpected Errors | 0 |
| Request Duration P50 / P95 / P99 | 4.69 ms / 5.63 ms / 9.73 ms |

**Takeaway:** Enforces configured rate limits and cannot be bypassed by rotating `session_id`.

---

## 8. Scenario E — Live Groq Smoke Benchmark (`live_groq.js`)

Workload: `1` VU, `5` sequential iterations with `2s` sleep against `ws://host.docker.internal:8080` (`openai/gpt-oss-120b` on Groq free tier).

| Metric | Measured |
| --- | ---: |
| Total Iterations | 5 (`ws 101` check: 5/5) |
| Errors (`live_groq_errors`) | 1 / 5 (20.00% — upstream Groq free-tier rate/API error) |
| End-to-End Latency (`live_groq_total_ms`) | min `2.66s`, med `2.69s`, avg `2.81s`, P95 `3.11s`, max `3.19s` |
| Server `llm.avg_latency_ms` | 2,265.6 ms (5 requests, 1 error) |
| Server `rag.avg_latency_ms` | 0.40 ms (5 queries, 0 errors) |

**Takeaway:** Live upstream inference (`~2.7s–3.2s`) is ~60–100x slower than internal Go/Redis/pgvector orchestration (`~1–10ms`) and is constrained by upstream free-tier TPM/RPM limits even at 1 VU.

---

## 9. Limitations & Architectural Trade-offs

1. **Docker Desktop NAT Overhead:** Running `grafana/k6` in Docker against `host.docker.internal` routes traffic through Windows/WSL2 NAT, causing ephemeral-port exhaustion under high TCP connection churn (>450 new handshakes/sec) earlier than native Linux loopback.
2. **Single-Instance Architecture:** Per P0/P1 design, rate limiting, concurrency guards, and `/metrics` are in-memory on a single backend instance.
3. **Mock vs. Real LLM:** High-concurrency tests isolate Go, WebSocket, Redis, and pgvector behavior; production chat concurrency is bounded by upstream LLM provider quotas and latencies.
