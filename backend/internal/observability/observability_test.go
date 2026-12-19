package observability

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestContextCorrelation(t *testing.T) {
	ctx := context.Background()
	ctx = WithRequestID(ctx, "req-123")
	ctx = WithSessionID(ctx, "sess-456")

	if got := RequestIDFromContext(ctx); got != "req-123" {
		t.Fatalf("expected req-123, got %q", got)
	}
	if got := SessionIDFromContext(ctx); got != "sess-456" {
		t.Fatalf("expected sess-456, got %q", got)
	}
	if LoggerFromContext(ctx) == nil {
		t.Fatal("expected non-nil logger")
	}
}

func TestMetrics_DistinguishesUnavailableFromZeroTokens(t *testing.T) {
	m := NewMetrics()

	// Call 1: unavailable token usage (nil)
	m.RecordLLMCall(50*time.Millisecond, nil, nil)
	// Call 2: explicitly reported 0 tokens
	m.RecordLLMCall(30*time.Millisecond, nil, &TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 0})
	// Call 3: reported non-zero tokens with error
	m.RecordLLMCall(20*time.Millisecond, errors.New("rate limit"), &TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15})

	snap := m.Snapshot()
	if snap.LLM.Requests != 3 || snap.LLM.Errors != 1 {
		t.Fatalf("unexpected LLM counts: %+v", snap.LLM)
	}
	if snap.LLM.TokensUnavailable != 1 || snap.LLM.TokensReported != 2 {
		t.Fatalf("expected 1 unavailable and 2 reported calls, got %+v", snap.LLM)
	}
	if snap.LLM.TotalTokens != 15 {
		t.Fatalf("expected 15 total tokens, got %d", snap.LLM.TotalTokens)
	}
}

func TestMetrics_ConcurrentRecordingAndBoundedErrors(t *testing.T) {
	m := NewMetrics()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.RecordRAGQuery(10*time.Millisecond, nil)
			m.RecordAPIError("4xx")
			m.RecordAPIError("5xx")
			m.RecordAPIError("ws")
			m.RecordAPIError("unknown_ignored")
		}()
	}
	wg.Wait()

	snap := m.Snapshot()
	if snap.RAG.Queries != 20 {
		t.Fatalf("expected 20 RAG queries, got %d", snap.RAG.Queries)
	}
	if snap.APIErrors.REST4xx != 20 || snap.APIErrors.REST5xx != 20 || snap.APIErrors.WS != 20 {
		t.Fatalf("unexpected API error counts: %+v", snap.APIErrors)
	}
}

func TestMetrics_TTFTAndStreamingMetrics(t *testing.T) {
	m := NewMetrics()
	m.RecordTTFT(40 * time.Millisecond)
	m.RecordTTFT(60 * time.Millisecond)
	m.RecordStreamingFallback()
	m.RecordStreamError()

	snap := m.Snapshot()
	if snap.LLM.TTFTCount != 2 || snap.LLM.AvgTTFTMs != 50 {
		t.Fatalf("expected TTFT count=2 avg=50ms, got count=%d avg=%v", snap.LLM.TTFTCount, snap.LLM.AvgTTFTMs)
	}
	if snap.LLM.StreamingFallbacks != 1 || snap.LLM.StreamErrors != 1 {
		t.Fatalf("expected fallbacks=1 streamErrors=1, got %+v", snap.LLM)
	}
	if snap.Runtime.Goroutines <= 0 {
		t.Fatalf("expected positive goroutine count, got %d", snap.Runtime.Goroutines)
	}
}
