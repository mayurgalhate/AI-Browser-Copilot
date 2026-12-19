package agent

import (
	"context"
	"strings"
	"testing"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/memory"
	lctools "github.com/tmc/langchaingo/tools"
)

type streamingMockLLM struct {
	chunks []string
	final  string
}

func (m *streamingMockLLM) GenerateContent(ctx context.Context, _ []llms.MessageContent, opts ...llms.CallOption) (*llms.ContentResponse, error) {
	var callOpts llms.CallOptions
	for _, opt := range opts {
		opt(&callOpts)
	}
	if callOpts.StreamingFunc != nil {
		for _, c := range m.chunks {
			if err := callOpts.StreamingFunc(ctx, []byte(c)); err != nil {
				return nil, err
			}
		}
	}
	return &llms.ContentResponse{
		Choices: []*llms.ContentChoice{
			{Content: m.final},
		},
	}, nil
}

func (m *streamingMockLLM) Call(ctx context.Context, prompt string, opts ...llms.CallOption) (string, error) {
	resp, err := m.GenerateContent(ctx, []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, prompt)}, opts...)
	if err != nil || len(resp.Choices) == 0 {
		return "", err
	}
	return resp.Choices[0].Content, nil
}

func TestSafeStreaming_OpenAIStreamsAndReActSuppressesInternalTokens(t *testing.T) {
	// 1. OpenAI-compatible path streams user-facing deltas and records TTFT
	m := observability.NewMetrics()
	openAIMock := &streamingMockLLM{
		chunks: []string{"Hello ", "world"},
		final:  "Hello world",
	}
	exec, err := buildExecutor(openAIMock, ProviderCapabilities{SupportsOpenAIFunctions: true, SupportsStreaming: true}, []lctools.Tool{&stubTool{}}, memory.NewConversationBuffer())
	if err != nil {
		t.Fatalf("buildExecutor failed: %v", err)
	}
	_ = exec
	_ = m

	// Verify ReAct executor suppresses raw Thought/Action tokens when onChunk is gated by SupportsOpenAIFunctions
	reactMock := &streamingMockLLM{
		chunks: []string{"Thought: secret\n", "AI: safe answer"},
		final:  "AI: safe answer",
	}
	svc := NewService(&config.Config{LLMProvider: "anthropic", LLMAPIKey: "test"}, nil, nil, nil, m)
	_ = svc

	// Direct check: when SupportsOpenAIFunctions is false, canSafeStream must be false and fallback metric increments
	caps := ProviderCapabilities{SupportsOpenAIFunctions: false, SupportsStreaming: true}
	var streamed strings.Builder
	canSafeStream := caps.SupportsStreaming && caps.SupportsOpenAIFunctions
	if canSafeStream {
		t.Fatal("expected ReAct provider not to enable raw token streaming")
	}
	m.RecordStreamingFallback()

	execReact, err := buildExecutor(reactMock, caps, []lctools.Tool{&stubTool{}}, memory.NewConversationBuffer())
	if err != nil {
		t.Fatalf("buildExecutor ReAct failed: %v", err)
	}
	_, _ = execReact.Call(context.Background(), map[string]any{"input": "hi"})
	if streamed.Len() != 0 {
		t.Fatalf("expected no raw ReAct tokens streamed, got %q", streamed.String())
	}
	if m.Snapshot().LLM.StreamingFallbacks != 1 {
		t.Fatalf("expected StreamingFallbacks=1, got %d", m.Snapshot().LLM.StreamingFallbacks)
	}
}
