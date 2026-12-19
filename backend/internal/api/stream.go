package api

import (
	"context"
	"sync"

	"browser-copilot-backend/internal/observability"
)

const (
	defaultMaxStreamChunks = 64
	defaultMaxStreamBytes  = 16 * 1024 // 16 KiB
)

// StreamEvent is the structured WebSocket envelope for streaming responses.
type StreamEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Delta     string `json:"delta,omitempty"`
	Text      string `json:"text,omitempty"`
	Error     string `json:"error,omitempty"`
}

// streamSession guarantees ordered stream_delta delivery, bounded chunk+byte buffering,
// and at most one terminal event (stream_end | stream_cancelled | stream_error).
type streamSession struct {
	requestID string
	maxChunks int
	maxBytes  int
	sendFn    func(StreamEvent) error
	cancelFn  context.CancelFunc
	metrics   *observability.Metrics

	mu            sync.Mutex
	closed        bool
	bufferedBytes int
	droppedDeltas int
	ch            chan string
	doneCh        chan struct{}
	closeOnce     sync.Once
	terminalOnce  sync.Once
}

func newStreamSession(
	requestID string,
	maxChunks int,
	maxBytes int,
	sendFn func(StreamEvent) error,
	cancelFn context.CancelFunc,
	metrics *observability.Metrics,
) *streamSession {
	if maxChunks <= 0 {
		maxChunks = defaultMaxStreamChunks
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxStreamBytes
	}
	ss := &streamSession{
		requestID: requestID,
		maxChunks: maxChunks,
		maxBytes:  maxBytes,
		sendFn:    sendFn,
		cancelFn:  cancelFn,
		metrics:   metrics,
		ch:        make(chan string, maxChunks),
		doneCh:    make(chan struct{}),
	}
	go ss.drain()
	return ss
}

// Enqueue buffers a non-empty delta unless the session is closed or bounded limits are exceeded.
// Slow-client policy: drop overflow deltas without blocking the LLM stream; stream_end carries the full authoritative text.
func (s *streamSession) Enqueue(delta string) bool {
	if delta == "" {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return false
	}
	if len(s.ch) >= s.maxChunks || s.bufferedBytes+len(delta) > s.maxBytes {
		s.droppedDeltas++
		return false
	}

	s.bufferedBytes += len(delta)
	s.ch <- delta
	return true
}

func (s *streamSession) drain() {
	defer close(s.doneCh)
	for delta := range s.ch {
		s.mu.Lock()
		s.bufferedBytes -= len(delta)
		s.mu.Unlock()

		if err := s.sendFn(StreamEvent{
			Type:      "stream_delta",
			RequestID: s.requestID,
			Delta:     delta,
		}); err != nil {
			s.metrics.RecordStreamError()
			if s.cancelFn != nil {
				s.cancelFn()
			}
			// Drain remaining queued deltas after write failure without sending.
			for range s.ch {
			}
			return
		}
	}
}

// Finish closes the delta buffer, waits for in-flight deltas to flush, and emits exactly one terminal event.
func (s *streamSession) Finish(termType, text, errMsg string) {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.ch)
		s.mu.Unlock()
	})
	<-s.doneCh

	s.terminalOnce.Do(func() {
		if err := s.sendFn(StreamEvent{
			Type:      termType,
			RequestID: s.requestID,
			Text:      text,
			Error:     errMsg,
		}); err != nil {
			s.metrics.RecordStreamError()
		}
	})
}

func (s *streamSession) DroppedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.droppedDeltas
}
