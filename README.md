# AI Browser Copilot

> An autonomous Chrome Extension (MV3) agent built with **Go**, **LangChainGo**, **React/TypeScript**, **Gorilla WebSockets**, **Redis**, and **PostgreSQL (`pgvector`)** for real-time page Q&A and deterministic browser automation.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)
![TypeScript](https://img.shields.io/badge/TypeScript-6.0-3178C6?logo=typescript&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-pgvector-4169E1?logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-7-DC382D?logo=redis&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-blue)

---

## Overview

Traditional LLM chat interfaces lack live browser context and cannot act on the page. **AI Browser Copilot** bridges a React Chrome Extension sidebar to a Go backend over persistent WebSockets, giving a **LangChainGo** agent deterministic control over the active tab while persisting session memory in **Redis** and semantic page history in **PostgreSQL (`pgvector`)**.

### Interaction Modes

| Mode | Purpose | How It Works |
| :--- | :--- | :--- |
| **Ask** | Page Q&A, summarization, & history recall | Augments the query with top-k `pgvector` RAG chunks from remembered pages and uses `extract_content` on the active tab. |
| **Act** | Autonomous browser control | Tags visible interactive DOM elements with deterministic `data-copilot-id` attributes and executes clicks, form fills, navigation, and scrolling. |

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
| `/health` | `GET` | Returns backend service health status. |
| `/ws` | `GET` | Persistent WebSocket endpoint for real-time agent execution and browser tool RPC. |
| `/chat` | `POST` | REST endpoint for agent inference (`session_id`, `message`, `mode`). |
| `/remember` | `POST` | Chunks and indexes a webpage (`url`, `title`, `content`) into PostgreSQL (`pgvector`). |
| `/history/:session_id` | `DELETE` | Clears Redis conversation history for a session. |

---

## Quick Start

### 1. Clone & Configure

```bash
git clone https://github.com/mayurgalhate/AI-Browser-Copilot.git
cd AI-Browser-Copilot
```

Create a `.env` file in the project root:

```env
GROQ_API_KEY=gsk_your_api_key_here
GROQ_MODEL=openai/gpt-oss-120b
```

### 2. Start Backend, Postgres (`pgvector`), and Redis

```bash
docker compose up --build -d
```

Verify the backend is running:

```bash
curl http://localhost:8080/health
```

### 3. Build & Load the Chrome Extension

```bash
cd extension
npm install
npm run build
```

1. Open `chrome://extensions/` in Chrome.
2. Enable **Developer mode** (top right).
3. Click **Load unpacked** and select `extension/dist/`.

---

## Configuration

| Variable | Description | Default |
| :--- | :--- | :--- |
| `GROQ_API_KEY` | API key for Groq inference | *(required)* |
| `GROQ_BASE_URL` | OpenAI-compatible Groq base URL | `https://api.groq.com/openai/v1` |
| `GROQ_MODEL` | Model ID passed to Groq | `openai/gpt-oss-120b` |
| `DB_URL` | PostgreSQL connection string | `postgres://postgres:secretpassword@postgres:5432/copilot_db?sslmode=disable` |
| `REDIS_URL` | Redis address | `redis:6379` |
| `PORT` | HTTP/WebSocket server port | `8080` |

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
