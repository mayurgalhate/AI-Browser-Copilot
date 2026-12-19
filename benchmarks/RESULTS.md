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
- **Load Generator:** `grafana/k6` Docker container, tested both via `host.docker.internal` (Windows/WSL2 NAT) and directly on `--network benchmarks_default` (`backend_bench:8080`).

### Measurement Boundaries, Units & Error Classification
- **Throughput Units:**
  - HTTP scenarios report `req/s` (`http_reqs`).
  - Churn WebSocket scenarios report `sessions/s` (1 session = 1 connect + 1 stream + close).
  - Persistent WebSocket scenarios report `streams/s` (`completed_streams/s + cancelled_streams/s`) and `msgs/s` (`ws_msgs_received/s`).
- **Client-side TTFT (`client_ttft_from_send_ms`):** Measured in k6 from `ws.send(chatPayload)` to receipt of the first `stream_delta` frame. Includes WebSocket transport, Redis history load, pgvector RAG retrieval, prompt construction, and mock LLM TTFT (`20ms`).
- **Server-side TTFT (`llm.avg_ttft_ms`):** Measured in Go (`backend/internal/observability/metrics.go`) from request acceptance to the first user-visible delta emitted to the client.
- **Error Classification:**
  - `ws_handshake_errors` / `ws_connect_errors`: WebSocket HTTP `101 Switching Protocols` upgrade failures.
  - `stream_errors`: `stream_error` / `error` frames or incomplete streams after a successful `101` handshake.
  - `rate_limit_rejected_429`: Expected HTTP `429` rejections in Scenario D (reported separately from unexpected errors).
- **Mock vs. Live:** Mock-LLM tests isolate Go backend, WebSocket hub, Redis, and PostgreSQL/pgvector overhead under controlled `20ms` TTFT / `~40ms` total LLM latency. They do **not** represent upstream LLM provider throughput or rate limits.

---

## 2. Go Micro-Benchmarks (RAG & Embedding Hot Path)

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

```powershell
Get-Content benchmarks/k6/rest_baseline.js | docker run --rm -i --add-host=host.docker.internal:host-gateway grafana/k6 run --summary-trend-stats="avg,min,med,max,p(90),p(95),p(99)" -
```

| Metric | Run 1 | Run 2 (Repeated) | Threshold |
| --- | ---: | ---: | --- |
| Total HTTP Requests | 81,873 (2,923.44 req/s) | 76,539 (2,733.09 req/s) | — |
| Unexpected Error Rate | 0.00% | 0.00% | `< 1%` (PASS) |
| `/health` P50 / P95 / P99 | 1.53 ms / 2.83 ms / — | 1.56 ms / 2.61 ms / 3.73 ms | P95 `< 50 ms` (PASS) |
| `/ready` P50 / P95 / P99 | 1.91 ms / 4.08 ms / — | 1.93 ms / 3.64 ms / 8.49 ms | P95 `< 100 ms` (PASS) |
| `/remember` P50 / P95 / P99 | 9.13 ms / 19.70 ms / — | 10.13 ms / 23.32 ms / 31.52 ms | — |

**Runtime & Pools After Run 1:** `7` goroutines, `7.31 MiB` heap, Postgres `open=10, idle=10, wait_count=0`, Redis `hits=27,282, timeouts=0`.

---

## 4. Scenario B — End-to-End RAG + Ask Chat (`rag_retrieval.js`)

Workload: 20 VUs over 28.2s performing Ask-mode WebSocket Q&A backed by pgvector retrieval and Mock LLM.

| Metric | Measured |
| --- | ---: |
| Completed Iterations | 5,948 (211.27 sessions/s) |
| Failure Rate | 0.00% |
| `rag_ask_chat_ms` P50 / P95 / P99 | 47.62 ms / 49.80 ms / 50.80 ms |
| Server `rag.avg_latency_ms` | 0.747 ms (5,948 queries, 0 errors) |
| Server `llm.avg_latency_ms` | 43.57 ms (5,948 requests, 0 errors) |
| Go Runtime & Pools | `11` goroutines, `7.30 MiB` heap, Postgres `wait_count=0`, Redis `hits=45,121, timeouts=0` |

---

## 5. Scenario C1 — Idle WebSocket Capacity: Docker Network vs. `host.docker.internal` (`ws_idle_capacity.js`)

Workload: `100`, `500`, and `1,000` VUs opening idle WebSocket connections (`8s` hold over `15s` duration).

| Concurrency (VUs) | Path | Successful / Total | Handshake Error Rate | Connect P50 / P95 / P99 |
| ---: | --- | ---: | ---: | ---: |
| 100 | `host.docker.internal` | 200 / 200 | 0.00% | 35.00 ms / 84.99 ms / 105.13 ms |
| 100 | `benchmarks_default` | 200 / 200 | **0.00%** | **3.00 ms / 38.00 ms / 39.00 ms** |
| 500 | `host.docker.internal` | 1,000 / 1,046 | 4.39% | 80.00 ms / 279.00 ms / 316.00 ms |
| 500 | `benchmarks_default` | 1,000 / 1,000 | **0.00%** | **7.00 ms / 77.00 ms / 80.00 ms** |
| 1,000 | `host.docker.internal` | 2,000 / 6,334 | 68.42% | 287.00 ms / 887.05 ms / 907.00 ms |
| 1,000 | `benchmarks_default` | 2,000 / 2,000 | **0.00%** | **5.00 ms / 133.00 ms / 137.00 ms** |

**Root-Cause Determination:** Running k6 directly on `--network benchmarks_default` (`ws://backend_bench:8080`) eliminated all handshake failures up to **1,000 concurrent idle WebSockets** (`0.00%` error, `133ms` P95 connect). This confirms the earlier 500/1,000-VU handshake failures originated in Windows Docker Desktop `host.docker.internal` NAT port-forwarding, not backend resource limits or authentication.

---

## 6. Scenario C2 — Rapid WS Churn (`ws_active_streaming.js`)

Workload: Each VU opens a new WebSocket connection on every iteration, sends 1 Ask-mode streaming request (20% cancelled mid-flight), and closes.

| VUs | Path | Sessions (Rate) | Handshake Err | Stream Err | Client TTFT P50 / P95 / P99 | Cancel P95 |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 10 (Run 1) | `host.docker.internal` | 3,181 (138.30/s) | 0.00% | 0.00% | 24 ms / 30 ms / 31 ms | 6 ms |
| 10 (Run 2) | `host.docker.internal` | 3,096 (134.39/s) | 0.00% | 0.00% | 25 ms / 31 ms / 33 ms | 6 ms |
| 50 | `host.docker.internal` | 11,176 (485.91/s) | 15.68% | — | 25 ms / 34 ms / 38 ms | 9 ms |
| 50 | `benchmarks_default` | 18,871 (819.11/s) | **0.00%** | **0.00%** | **22 ms / 24 ms / 28 ms** | **1 ms** |
| 100 | `host.docker.internal` | 5,477 (238.09/s) | 87.29% | — | 29 ms / 38 ms / 44 ms | 10.59 ms |
| 100 | `benchmarks_default` | 36,520 (1,585.99/s) | **0.00%** | **0.00%** | **23 ms / 29 ms / 36 ms** | **2 ms** |

**Takeaway:** On the Docker network (`benchmarks_default`), the backend sustained **1,585.99 new WebSocket sessions/s** (`9,527 WS msgs received/s`) at 100 VUs with `0.00%` handshake or stream errors.

---

## 7. Scenario C3 — Persistent Active WebSocket Streaming (`ws_persistent_streaming.js`)

Workload: Mirrors real Chrome extension usage on `--network benchmarks_default`. Each VU opens **one** persistent WebSocket connection and sends `20` sequential Ask-mode streaming requests (20% cancelled mid-flight).

| VUs | Total Streams (Rate) | Handshake Err | Stream Err | Client TTFT P50 / P95 / P99 | Stream Total P50 / P95 | Cancel P95 |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 50 | 1,000 (1,274.95/s) | 0.00% | **0.00%** | 24 ms / 31 ms / 40 ms | 46 ms / 52.04 ms | 1 ms |
| 100 | 1,992 (2,352.35/s) | 0.00% | **0.40%** | 25 ms / 36 ms / 43 ms | 48 ms / 56.00 ms | 3 ms |
| 250 | 4,195 (1,420.67/s) | 0.00% | **16.10%** | 116 ms / 302 ms / 389 ms | 150 ms / 304.00 ms | 42 ms |
| 500 | 8,862 (1,847.54/s) | 0.00% | **11.38%** | 163 ms / 459 ms / 603 ms | 212 ms / 548.00 ms | 77 ms |

### Bottleneck Diagnosis (From `/metrics` & `docker stats` After C3)
- **Server `/metrics`:** `postgres.wait_count = 6,803`, `postgres.wait_duration_ms = 175,550 ms`, `rag.errors_total = 13,800`, `llm.avg_ttft_ms = 36.57 ms`, `goroutines = 911`, `heap_alloc_mb = 77.02 MiB`, Redis `timeouts = 0`.
- **Docker Stats:** `copilot_backend_bench` `0.09% CPU / 182.4 MiB`; `copilot_postgres_bench` `0.00% CPU / 53.7 MiB`; `copilot_redis_bench` `0.49% CPU / 12.93 MiB`; `copilot_mockllm` `0.00% CPU / 148.3 MiB`.
- **Root Cause:** With `DB_MAX_OPEN_CONNS=25`, `250–500` concurrent active streams contending for pgvector RAG queries (`SearchRelevantPages`) saturate the 25-connection Postgres pool (`6,803` pool waits totaling `175.55s`), causing RAG context timeouts and TTFT degradation above 100 concurrent active streams.

---

## 8. Scenario D — Production Rate Limiting Verification (`rate_limit.js`)

Workload: 25 rapid `POST /remember` requests against `copilot_backend_bench` (`BENCH_RATE_LIMIT_RPM=60`), rotating `session_id` on every request (`bypass_attempt_0..24`).

| Metric | Measured |
| --- | ---: |
| Allowed (`200 OK`) | 15 |
| Rate-Limited (`429 Too Many Requests`) | 10 (40.00%) |
| Unexpected Errors | 0 |
| Request Duration P50 / P95 / P99 | 4.69 ms / 5.63 ms / 9.73 ms |

---

## 9. Scenario E — Live Groq Smoke Benchmark (`live_groq.js`)

Workload: `1` VU, `5` sequential iterations with `2s` sleep against `ws://host.docker.internal:8080`.

| Metric | Measured |
| --- | ---: |
| Total Iterations | 5 (`ws 101` check: 5/5) |
| Errors (`live_groq_errors`) | 1 / 5 (20.00%) |
| End-to-End Latency (`live_groq_total_ms`) | min `2.66s`, med `2.69s`, avg `2.81s`, P95 `3.11s`, max `3.19s` |
| Server `llm.avg_latency_ms` / `rag.avg_latency_ms` | 2,265.6 ms / 0.40 ms |

**Log Investigation (`copilot_backend`, `req_groq_3` / `live_groq_bench_3`):**
The single failure (`duration_ms: 101`) was confirmed in backend logs as an upstream Groq free-tier TPM limit error on `openai/gpt-oss-20b`:
> `API returned unexpected status code: 429: Rate limit reached for model openai/gpt-oss-20b ... on tokens per minute (TPM): Limit 8000, Used 5521, Requested 2647. Please try again in 1.26s.`

---

## 10. Remaining Limitations

1. **Postgres Pool Contention Above 100 Concurrent Active Streams:** Under mock-LLM speeds (`40ms`), `DB_MAX_OPEN_CONNS=25` saturates above ~100 simultaneous active RAG streams. Under real LLM latencies (`2.7s+`), fewer streams hit Postgres simultaneously, though pooling/caching would be required for >100 concurrent RAG queries/sec.
2. **Single-Instance Architecture:** Per P0/P1 design, rate limiting, concurrency guards, and `/metrics` are in-memory on a single backend instance.
3. **Mock vs. Real LLM:** High-concurrency tests isolate Go, WebSocket, Redis, and pgvector behavior; production chat concurrency is bounded by upstream LLM provider quotas (`8,000 TPM` on Groq free tier).
