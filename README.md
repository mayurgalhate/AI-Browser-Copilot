# AI Browser Copilot

Chrome extension copilot with **Ask** and **Act** modes for page Q&A and browser automation.

![Go](https://img.shields.io/badge/Go-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-61DAFB?logo=react&logoColor=black)
![TypeScript](https://img.shields.io/badge/TypeScript-3178C6?logo=typescript&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-4169E1?logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-DC382D?logo=redis&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-2496ED?logo=docker&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-blue)

---

## Overview

Copy-pasting web pages into a separate chat tab gets old fast. **AI Browser Copilot** puts a sidebar right inside Chrome that talks to a Go backend over WebSockets, so you can ask questions about the page you're reading or let the agent click, scroll, and fill forms for you.

Session history lives in Redis, and pages you save get indexed in PostgreSQL (`pgvector`) so you can search across things you've read earlier.

* **Ask mode:** Reads the active tab (`extract_content`) and pulls relevant chunks from your saved `pgvector` history before answering.
* **Act mode:** Tags visible buttons, links, and inputs with `data-copilot-id` so the agent can reliably click, type, scroll, and navigate without guessing CSS selectors.

---

## Architecture

```mermaid
flowchart LR
    UI["Chrome Sidebar (React + TS)"] <-->|Chrome Runtime Messages| SW["Service Worker (WS Client)"]
    SW <-->|"WebSocket /ws (Ping/Pong + Async RPC)"| WS["Go / Gin + Gorilla WS"]
    SW <-->|"DOM Actions & Extraction"| CS["Content Script (extractor.ts / interactor.ts)"]
    WS --> AG["LangChainGo ReAct Agent"]
    AG <-->|OpenAI-Compatible API| GROQ["Groq LLM (GROQ_MODEL)"]
    AG <-->|Rolling 20-Turn History| REDIS[("Redis")]
    AG <-->|HNSW Vector Search| PG[("PostgreSQL + pgvector")]
```

### Key Engineering Decisions

* **Async RPC-over-WebSockets (`SessionManager`):** Rather than polling REST endpoints, `DispatchAction` registers a per-request Go channel guarded by `sync.Mutex` with a 30s `select` timeout, pausing an LLM tool call until the Chrome extension executes the DOM action and returns the result over `/ws`.
* **WebSocket Keep-Alive:** Server-side ping/pong heartbeats (`20s` ping interval, `60s` pong deadline) keep long-lived extension connections healthy and clean up dead sockets.
* **Deterministic DOM Grounding:** `extractor.ts` assigns stable `data-copilot-id` attributes to visible interactive elements (`button`, `a`, `input`, `select`, `textarea`) prior to inference, eliminating brittle LLM CSS-selector hallucinations.
* **Hybrid Memory & RAG:** Redis stores rolling 20-turn session history (`24h` TTL) for sub-millisecond context retrieval, while `POST /remember` chunks webpage text (`1000` chars, `150` overlap) and indexes `768`-dim embeddings in `pgvector` with an HNSW index.

---

## Agent Tools

| # | Tool | Description |
| :--- | :--- | :--- |
| 1 | `navigate` | Navigates the active tab to a target URL. |
| 2 | `extract_content` | Extracts up to 5,000 characters of visible text from the current page. |
| 3 | `extract_elements` | Returns JSON of visible interactive elements with stable `data-copilot-id` IDs. |
| 4 | `click_element` | Clicks an element by `id` or `data-copilot-id`. |
| 5 | `fill_input` | Sets an input value and dispatches `input` / `change` events for React/Vue apps. |
| 6 | `scroll` | Scrolls the viewport (`down`, `up`, `top`, `bottom`). |
| 7 | `browser_history` | Controls browser navigation (`back`, `forward`, `refresh`). |
| 8 | `get_current_url` | Returns the active tab's URL. |

---

## API Endpoints

| Endpoint | Method | Description |
| :--- | :--- | :--- |
| `/health` | `GET` | Liveness probe (`200 OK` when the server process is up). |
| `/ready` | `GET` | Readiness probe (`200 OK` when PostgreSQL & Redis respond within 2s, else `503`). |
| `/metrics` | `GET` | Protected process metrics (LLM latency/tokens, RAG latency, bounded API error counts). |
| `/auth/ws-ticket` | `POST` | Issues a short-lived, single-use WebSocket ticket bound to `session_id` and client identity. |
| `/ws` | `GET` | Persistent WebSocket endpoint for real-time agent execution and browser tool RPC. |
| `/chat` | `POST` | REST endpoint for agent inference (`session_id`, `message`, `mode`). |
| `/remember` | `POST` | Chunks and indexes a webpage (`url`, `title`, `content`) into PostgreSQL (`pgvector`). |
| `/remember/batch` | `POST` | Batch-indexes open browser tabs for a session with `content_hash` deduplication. |
| `/history/:session_id` | `DELETE` | Clears Redis conversation history for a session. |

---

## Quick Start

### Option A: Cross-Platform Full Stack (Docker Compose — Windows, macOS, Linux)

No local Go, PostgreSQL, Redis, or WSL2 installation is required to run the backend.

1. **Clone & configure `.env`** in the project root:
   ```bash
   git clone https://github.com/mayurgalhate/AI-Browser-Copilot.git
   cd AI-Browser-Copilot
   ```
   ```env
   GROQ_API_KEY=gsk_your_api_key_here
   GROQ_MODEL=openai/gpt-oss-120b
   ```

2. **Start Backend, PostgreSQL (`pgvector`), and Redis:**
   ```bash
   docker compose up --build -d
   curl http://localhost:8080/health   # {"status":"ok"}
   curl http://localhost:8080/ready    # {"postgres":"up","redis":"up","status":"ready"}
   ```

3. **Build & Load the Chrome Extension** (requires Node.js 22+):
   ```bash
   cd extension
   npm ci
   npm run build
   ```
   Open `chrome://extensions/`, enable **Developer mode**, click **Load unpacked**, and select `extension/dist/`. (Use the `⚙️` icon in the sidebar to point the extension to a custom backend URL or API token without rebuilding.)

### Option B: Native Development Workflow (Linux / macOS / Windows WSL2)

Keep `postgres` and `redis` in Docker while running Go and Node.js natively for fast `-race` tests and builds:

```bash
# 1. Start stateful dependencies only
docker compose up -d postgres redis

# 2. Run backend natively (stop containerized backend first if running: docker compose stop backend)
cd backend
go vet ./...
go test -race -count=1 ./...
DB_URL="postgres://postgres:secretpassword@127.0.0.1:5432/copilot_db?sslmode=disable" REDIS_URL="127.0.0.1:6379" go run main.go

# 3. Build & test extension
cd ../extension
npm ci && npm test && npm run build
```

* **Windows + WSL2 tip:** Keep the repository inside the WSL2 Linux filesystem (`~/AI-Browser-Copilot`), set `COMPOSE_PROJECT_NAME=aibrowsercopilot` in `.env` if reusing existing Docker volumes, and load `\\wsl.localhost\Ubuntu-24.04\home\<user>\AI-Browser-Copilot\extension\dist` in Windows Chrome.

### Benchmarking

Run isolated load tests with `benchmarks/docker-compose.bench.yml` and `k6` (see [benchmarks/RESULTS.md](benchmarks/RESULTS.md) for methodology and baseline metrics).

---

## Usage Guide

1. Open any webpage and click the **AI Browser Copilot** extension icon to open the sidebar.
2. Check the status indicator shows **Online** (connected to `ws://localhost:8080/ws`).
3. Pick a mode and type a prompt:
   * **Ask mode:** `"Summarize this page"` or `"What are the main takeaways from the article I saved earlier?"`
   * **Act mode:** `"Open youtube.com"`, `"Scroll down"`, or `"Fill the search box with Go concurrency and press submit"`
4. To save a page into `pgvector` for later Ask-mode recall:
   ```bash
   curl -X POST http://localhost:8080/remember \
     -H "Content-Type: application/json" \
     -d '{"url":"https://example.com","title":"Example","content":"Page text here"}'
   ```
5. To reset a chat session in Redis:
   ```bash
   curl -X DELETE http://localhost:8080/history/default_session
   ```

---

## Configuration

### Environment Variables (`.env`)

```env
LLM_PROVIDER=groq # groq | openai | anthropic | gemini | openrouter | ollama
LLM_API_KEY=      # Optional unified key (or set GROQ_API_KEY / OPENAI_API_KEY / ANTHROPIC_API_KEY / GEMINI_API_KEY / OPENROUTER_API_KEY)
LLM_MODEL=        # Optional model override
LLM_BASE_URL=     # Optional custom OpenAI-compatible base URL
GROQ_API_KEY=     # Groq API key (backward-compatible default)
GROQ_MODEL=       # Groq model ID (default: openai/gpt-oss-120b)
APP_ENV=development # Set to production to require API_AUTH_TOKEN & explicit ALLOWED_ORIGINS
API_AUTH_TOKEN=     # Required in production (Bearer / X-API-Key)
ALLOWED_ORIGINS=    # Comma-separated trusted origins (defaults to localhost & chrome-extension://* in development)
RATE_LIMIT_RPM=60   # Per-client request rate limit per minute
DB_URL=             # PostgreSQL + pgvector connection string
DB_MAX_OPEN_CONNS=25   # Configurable starting point (not benchmark-derived)
DB_MAX_IDLE_CONNS=10   # Clamped to DB_MAX_OPEN_CONNS
DB_CONN_MAX_LIFETIME=5m
REDIS_URL=          # Redis session store address
REDIS_POOL_SIZE=25     # Configurable starting point (not benchmark-derived)
PORT=               # HTTP/WebSocket server port (default: 8080)
```

> **Deployment scope:** The current architecture targets a **single trusted user** (shared `API_AUTH_TOKEN` identity) and a **single backend instance** (in-memory WebSocket connection registry, rate limiter, and session guard).

> **Streaming & Slow-Client Policy:** WebSocket streaming uses a bounded per-request buffer (`64` chunks / `16 KiB` max). For slow clients, overflow `stream_delta` chunks are dropped without blocking the LLM stream, and `stream_end` always delivers the authoritative full response text. Write failures or `5s` write timeouts abort the stream and cancel execution.

---

## Testing

### Backend (Go)

```bash
cd backend
go vet ./...
go test -v ./...
```

*(On Windows environments with Application Control blocking `%TEMP%` test binaries, run via Docker:)*

```powershell
docker run --rm -v "${PWD}\backend:/app" -w /app golang:alpine go test -v ./...
```

### Extension (Vitest + jsdom)

```bash
cd extension
npm test
npm run lint
```

---

## Project Structure

```text
AI-Browser-Copilot/
├── backend/
│   ├── internal/
│   │   ├── agent/          # LangChainGo agent, Redis history, pgvector RAG
│   │   ├── api/            # Gin HTTP handlers, Gorilla WebSocket handler & tests
│   │   ├── config/         # Environment config loader
│   │   ├── db/             # PostgreSQL & Redis initialization
│   │   ├── models/         # Shared data models
│   │   └── tools/          # 8 browser tools + SessionManager RPC & tests
│   ├── migrations/
│   │   └── 001_init.sql    # PostgreSQL + pgvector HNSW schema
│   ├── Dockerfile          # Multi-stage Go -> Alpine image
│   ├── Makefile
│   └── main.go
├── extension/
│   ├── src/
│   │   ├── background/     # MV3 Service Worker (WebSocket client)
│   │   ├── content/        # DOM extractor.ts & interactor.ts
│   │   ├── hooks/          # useCopilotChat state hook
│   │   ├── types/          # Shared TypeScript message types
│   │   └── App.tsx         # React sidebar UI (Ask & Act modes)
│   ├── tests/
│   │   └── content.test.ts # Vitest unit tests
│   ├── vitest.config.ts
│   └── vite.config.ts
└── docker-compose.yml
```

---

## License

Distributed under the MIT License.
