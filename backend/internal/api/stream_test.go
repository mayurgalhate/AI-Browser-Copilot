package api

import (
	"context"
	"sync"
	"testing"

	"browser-copilot-backend/internal/observability"
)

func TestStreamSession_OrderedEventsAndSingleTerminal(t *testing.T) {
	var mu sync.Mutex
	var events []StreamEvent

	ss := newStreamSession("req_1", 16, 1024, func(ev StreamEvent) error {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		return nil
	}, nil, observability.NewMetrics())

	if !ss.Enqueue("Hello ") || !ss.Enqueue("world") {
		t.Fatal("expected Enqueue to accept valid deltas")
	}

	ss.Finish("stream_end", "Hello world", "")
	// Second Finish and late Enqueue must be no-ops
	ss.Finish("stream_error", "", "late error")
	if ss.Enqueue("after finish") {
		t.Fatal("expected Enqueue after Finish to return false")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 {
		t.Fatalf("expected exactly 3 events (2 deltas + 1 terminal), got %d: %+v", len(events), events)
	}
	if events[0].Delta != "Hello " || events[1].Delta != "world" {
		t.Fatalf("unexpected delta order: %+v", events)
	}
	if events[2].Type != "stream_end" || events[2].Text != "Hello world" {
		t.Fatalf("expected single stream_end terminal event, got %+v", events[2])
	}
}

func TestStreamSession_BoundedChunksAndBytesSlowClient(t *testing.T) {
	gate := make(chan struct{})
	var mu sync.Mutex
	var events []StreamEvent

	// Max 3 chunks, max 10 bytes
	ss := newStreamSession("req_slow", 3, 10, func(ev StreamEvent) error {
		if ev.Type == "stream_delta" {
			<-gate
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		return nil
	}, nil, observability.NewMetrics())

	// First delta enters drainer (blocks on gate), leaving buffer empty
	ss.Enqueue("1234")
	// Fill byte budget (5 + 5 = 10 bytes)
	ss.Enqueue("56789")
	ss.Enqueue("abcde")
	// Exceeds byte budget -> must drop without blocking
	if ss.Enqueue("overflow") {
		t.Fatal("expected overflow delta exceeding byte budget to be dropped")
	}
	if ss.DroppedCount() == 0 {
		t.Fatal("expected DroppedCount > 0")
	}

	close(gate)
	ss.Finish("stream_end", "full authoritative response", "")

	mu.Lock()
	defer mu.Unlock()
	last := events[len(events)-1]
	if last.Type != "stream_end" || last.Text != "full authoritative response" {
		t.Fatalf("expected authoritative stream_end, got %+v", last)
	}
}

func TestSessionGuard_CancelAndStaleRequestID(t *testing.T) {
	g := NewSessionGuard()
	cancelled := false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if !g.TryAcquireWithCancel("sess_1", "req_active", func() {
		cancelled = true
		cancel()
	}) {
		t.Fatal("expected TryAcquireWithCancel to succeed")
	}

	// Stale request_id must not cancel active execution
	if g.Cancel("sess_1", "req_stale") {
		t.Fatal("expected stale request_id cancel to return false")
	}
	if cancelled || ctx.Err() != nil {
		t.Fatal("expected active request not to be cancelled by stale request_id")
	}

	// Stale request_id must not release active guard
	g.ReleaseRequest("sess_1", "req_stale")
	if g.ActiveCount() != 1 {
		t.Fatal("expected active guard to remain held")
	}

	// Active request_id cancels cleanly
	if !g.Cancel("sess_1", "req_active") || !cancelled || ctx.Err() == nil {
		t.Fatal("expected active request_id to cancel execution")
	}

	g.ReleaseRequest("sess_1", "req_active")
	if g.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount 0 after release, got %d", g.ActiveCount())
	}
}
