package observability

import (
	"database/sql"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// TokenUsage distinguishes reported token counts (including an explicit 0) from unavailable usage (nil).
type TokenUsage struct {
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
}

// Metrics stores lock-free process metrics with bounded labels.
type Metrics struct {
	llmRequests            atomic.Int64
	llmErrors              atomic.Int64
	llmLatencyMsTotal      atomic.Int64
	llmTTFTMsTotal         atomic.Int64
	llmTTFTCount           atomic.Int64
	llmStreamingFallbacks  atomic.Int64
	llmStreamErrors        atomic.Int64
	llmTokensReported      atomic.Int64
	llmTokensUnavailable   atomic.Int64
	llmPromptTokensTotal   atomic.Int64
	llmCompletionTokensTot atomic.Int64
	llmTotalTokens         atomic.Int64

	ragQueries        atomic.Int64
	ragErrors         atomic.Int64
	ragLatencyMsTotal atomic.Int64

	apiErrors4xx atomic.Int64
	apiErrors5xx atomic.Int64
	wsErrors     atomic.Int64
}

func NewMetrics() *Metrics {
	return &Metrics{}
}

func (m *Metrics) RecordLLMCall(duration time.Duration, err error, usage *TokenUsage) {
	if m == nil {
		return
	}
	m.llmRequests.Add(1)
	m.llmLatencyMsTotal.Add(duration.Milliseconds())
	if err != nil {
		m.llmErrors.Add(1)
	}
	if usage == nil {
		m.llmTokensUnavailable.Add(1)
		return
	}
	m.llmTokensReported.Add(1)
	m.llmPromptTokensTotal.Add(usage.PromptTokens)
	m.llmCompletionTokensTot.Add(usage.CompletionTokens)
	m.llmTotalTokens.Add(usage.TotalTokens)
}

func (m *Metrics) RecordTTFT(duration time.Duration) {
	if m == nil {
		return
	}
	m.llmTTFTMsTotal.Add(duration.Milliseconds())
	m.llmTTFTCount.Add(1)
}

func (m *Metrics) RecordStreamingFallback() {
	if m == nil {
		return
	}
	m.llmStreamingFallbacks.Add(1)
}

func (m *Metrics) RecordStreamError() {
	if m == nil {
		return
	}
	m.llmStreamErrors.Add(1)
}

func (m *Metrics) RecordRAGQuery(duration time.Duration, err error) {
	if m == nil {
		return
	}
	m.ragQueries.Add(1)
	m.ragLatencyMsTotal.Add(duration.Milliseconds())
	if err != nil {
		m.ragErrors.Add(1)
	}
}

// RecordAPIError increments bounded error counters ("4xx", "5xx", or "ws").
func (m *Metrics) RecordAPIError(category string) {
	if m == nil {
		return
	}
	switch category {
	case "4xx":
		m.apiErrors4xx.Add(1)
	case "5xx":
		m.apiErrors5xx.Add(1)
	case "ws":
		m.wsErrors.Add(1)
	}
}

type MetricsSnapshot struct {
	LLM struct {
		Requests           int64   `json:"requests_total"`
		Errors             int64   `json:"errors_total"`
		AvgLatencyMs       float64 `json:"avg_latency_ms"`
		AvgTTFTMs          float64 `json:"avg_ttft_ms"`
		TTFTCount          int64   `json:"ttft_samples"`
		StreamingFallbacks int64   `json:"streaming_fallback_calls"`
		StreamErrors       int64   `json:"stream_errors_total"`
		TokensReported     int64   `json:"token_usage_reported_calls"`
		TokensUnavailable int64   `json:"token_usage_unavailable_calls"`
		PromptTokens      int64   `json:"prompt_tokens_total"`
		CompletionTokens  int64   `json:"completion_tokens_total"`
		TotalTokens       int64   `json:"total_tokens"`
	} `json:"llm"`
	RAG struct {
		Queries      int64   `json:"queries_total"`
		Errors       int64   `json:"errors_total"`
		AvgLatencyMs float64 `json:"avg_latency_ms"`
	} `json:"rag"`
	APIErrors struct {
		REST4xx int64 `json:"rest_4xx"`
		REST5xx int64 `json:"rest_5xx"`
		WS      int64 `json:"ws_errors"`
	} `json:"api_errors"`
	Runtime struct {
		Goroutines      int     `json:"goroutines"`
		HeapAllocMB     float64 `json:"heap_alloc_mb"`
		SysMB           float64 `json:"sys_mb"`
		GCCount         uint32  `json:"gc_count"`
		GCPauseTotalMs  float64 `json:"gc_pause_total_ms"`
	} `json:"runtime"`
	Pools struct {
		Postgres *PostgresPoolStats `json:"postgres,omitempty"`
		Redis    *RedisPoolStats    `json:"redis,omitempty"`
	} `json:"pools"`
}

type PostgresPoolStats struct {
	OpenConnections int     `json:"open_connections"`
	InUse           int     `json:"in_use"`
	Idle            int     `json:"idle"`
	WaitCount       int64   `json:"wait_count"`
	WaitDurationMs  float64 `json:"wait_duration_ms"`
}

type RedisPoolStats struct {
	TotalConns uint32 `json:"total_conns"`
	IdleConns  uint32 `json:"idle_conns"`
	StaleConns uint32 `json:"stale_conns"`
	Hits       uint32 `json:"hits"`
	Misses     uint32 `json:"misses"`
	Timeouts   uint32 `json:"timeouts"`
}

func (m *Metrics) Snapshot() MetricsSnapshot {
	return m.SnapshotWithPools(nil, nil)
}

func (m *Metrics) SnapshotWithPools(pg *sql.DB, rdb *redis.Client) MetricsSnapshot {
	var snap MetricsSnapshot
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	snap.Runtime.Goroutines = runtime.NumGoroutine()
	snap.Runtime.HeapAllocMB = float64(ms.HeapAlloc) / (1024 * 1024)
	snap.Runtime.SysMB = float64(ms.Sys) / (1024 * 1024)
	snap.Runtime.GCCount = ms.NumGC
	snap.Runtime.GCPauseTotalMs = float64(ms.PauseTotalNs) / 1e6

	if pg != nil {
		st := pg.Stats()
		snap.Pools.Postgres = &PostgresPoolStats{
			OpenConnections: st.OpenConnections,
			InUse:           st.InUse,
			Idle:            st.Idle,
			WaitCount:       st.WaitCount,
			WaitDurationMs:  float64(st.WaitDuration.Milliseconds()),
		}
	}
	if rdb != nil {
		st := rdb.PoolStats()
		snap.Pools.Redis = &RedisPoolStats{
			TotalConns: st.TotalConns,
			IdleConns:  st.IdleConns,
			StaleConns: st.StaleConns,
			Hits:       st.Hits,
			Misses:     st.Misses,
			Timeouts:   st.Timeouts,
		}
	}

	if m == nil {
		return snap
	}

	llmReqs := m.llmRequests.Load()
	snap.LLM.Requests = llmReqs
	snap.LLM.Errors = m.llmErrors.Load()
	if llmReqs > 0 {
		snap.LLM.AvgLatencyMs = float64(m.llmLatencyMsTotal.Load()) / float64(llmReqs)
	}
	ttftCount := m.llmTTFTCount.Load()
	snap.LLM.TTFTCount = ttftCount
	if ttftCount > 0 {
		snap.LLM.AvgTTFTMs = float64(m.llmTTFTMsTotal.Load()) / float64(ttftCount)
	}
	snap.LLM.StreamingFallbacks = m.llmStreamingFallbacks.Load()
	snap.LLM.StreamErrors = m.llmStreamErrors.Load()
	snap.LLM.TokensReported = m.llmTokensReported.Load()
	snap.LLM.TokensUnavailable = m.llmTokensUnavailable.Load()
	snap.LLM.PromptTokens = m.llmPromptTokensTotal.Load()
	snap.LLM.CompletionTokens = m.llmCompletionTokensTot.Load()
	snap.LLM.TotalTokens = m.llmTotalTokens.Load()

	ragQ := m.ragQueries.Load()
	snap.RAG.Queries = ragQ
	snap.RAG.Errors = m.ragErrors.Load()
	if ragQ > 0 {
		snap.RAG.AvgLatencyMs = float64(m.ragLatencyMsTotal.Load()) / float64(ragQ)
	}

	snap.APIErrors.REST4xx = m.apiErrors4xx.Load()
	snap.APIErrors.REST5xx = m.apiErrors5xx.Load()
	snap.APIErrors.WS = m.wsErrors.Load()
	return snap
}
