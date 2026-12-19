package agent

import (
	"context"
	"strings"
	"testing"

	"browser-copilot-backend/internal/config"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/memory"
	lctools "github.com/tmc/langchaingo/tools"
)

func TestNewLLM_ProvidersAndValidation(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name              string
		cfg               *config.Config
		wantErr           bool
		errSubstr         string
		wantOpenAIFunc    bool
		wantStreaming     bool
	}{
		{
			name:      "nil config",
			cfg:       nil,
			wantErr:   true,
			errSubstr: "config is nil",
		},
		{
			name: "unsupported provider",
			cfg: &config.Config{
				LLMProvider: "unknown-llm",
			},
			wantErr:   true,
			errSubstr: "unsupported LLM_PROVIDER",
		},
		{
			name: "groq missing key",
			cfg: &config.Config{
				LLMProvider: "groq",
			},
			wantErr:   true,
			errSubstr: "requires an API key",
		},
		{
			name: "groq valid",
			cfg: &config.Config{
				LLMProvider: "groq",
				LLMAPIKey:   "gsk_test",
				LLMBaseURL:  "https://api.groq.com/openai/v1",
				LLMModel:    "openai/gpt-oss-120b",
			},
			wantOpenAIFunc: true,
			wantStreaming:  true,
		},
		{
			name: "openai valid",
			cfg: &config.Config{
				LLMProvider: "openai",
				LLMAPIKey:   "sk-test",
				LLMModel:    "gpt-4o-mini",
			},
			wantOpenAIFunc: true,
			wantStreaming:  true,
		},
		{
			name: "openrouter valid",
			cfg: &config.Config{
				LLMProvider: "openrouter",
				LLMAPIKey:   "or-test",
				LLMBaseURL:  "https://openrouter.ai/api/v1",
				LLMModel:    "openai/gpt-4o-mini",
			},
			wantOpenAIFunc: true,
			wantStreaming:  true,
		},
		{
			name: "ollama valid without external key or explicit URL",
			cfg: &config.Config{
				LLMProvider: "ollama",
			},
			wantOpenAIFunc: true,
			wantStreaming:  true,
		},
		{
			name: "anthropic missing key",
			cfg: &config.Config{
				LLMProvider: "anthropic",
			},
			wantErr:   true,
			errSubstr: "anthropic provider requires",
		},
		{
			name: "anthropic valid",
			cfg: &config.Config{
				LLMProvider: "anthropic",
				LLMAPIKey:   "sk-ant-test",
				LLMModel:    "claude-3-5-sonnet-latest",
			},
			wantOpenAIFunc: false,
			wantStreaming:  true,
		},
		{
			name: "gemini missing key",
			cfg: &config.Config{
				LLMProvider: "gemini",
			},
			wantErr:   true,
			errSubstr: "gemini provider requires",
		},
		{
			name: "gemini valid",
			cfg: &config.Config{
				LLMProvider: "gemini",
				LLMAPIKey:   "AIza-test",
				LLMModel:    "gemini-2.5-flash",
			},
			wantOpenAIFunc: false,
			wantStreaming:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			llm, caps, err := NewLLM(ctx, tc.cfg)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.errSubstr)
				}
				if !strings.Contains(err.Error(), tc.errSubstr) {
					t.Fatalf("expected error containing %q, got %q", tc.errSubstr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if llm == nil {
				t.Fatal("expected non-nil llms.Model")
			}
			if caps.SupportsOpenAIFunctions != tc.wantOpenAIFunc {
				t.Errorf("SupportsOpenAIFunctions = %v, want %v", caps.SupportsOpenAIFunctions, tc.wantOpenAIFunc)
			}
			if caps.SupportsStreaming != tc.wantStreaming {
				t.Errorf("SupportsStreaming = %v, want %v", caps.SupportsStreaming, tc.wantStreaming)
			}
		})
	}
}

type mockLLM struct {
	sawFunctions bool
	calls        int
	responses    []*llms.ContentResponse
}

func (m *mockLLM) GenerateContent(_ context.Context, _ []llms.MessageContent, opts ...llms.CallOption) (*llms.ContentResponse, error) {
	var callOpts llms.CallOptions
	for _, opt := range opts {
		opt(&callOpts)
	}
	if len(callOpts.Functions) > 0 {
		m.sawFunctions = true
	}
	idx := m.calls
	if idx >= len(m.responses) {
		idx = len(m.responses) - 1
	}
	m.calls++
	return m.responses[idx], nil
}

func (m *mockLLM) Call(ctx context.Context, prompt string, opts ...llms.CallOption) (string, error) {
	resp, err := m.GenerateContent(ctx, []llms.MessageContent{llms.TextParts(llms.ChatMessageTypeHuman, prompt)}, opts...)
	if err != nil || len(resp.Choices) == 0 {
		return "", err
	}
	return resp.Choices[0].Content, nil
}

type stubTool struct{}

func (s *stubTool) Name() string        { return "stub_tool" }
func (s *stubTool) Description() string { return "stub" }
func (s *stubTool) Call(_ context.Context, input string) (string, error) {
	return "stub_ok:" + input, nil
}

func TestBuildExecutor_OpenAIFunctionsAndReActRecovery(t *testing.T) {
	// 1. OpenAI-compatible path passes Functions
	openAIMock := &mockLLM{
		responses: []*llms.ContentResponse{
			{Choices: []*llms.ContentChoice{{Content: "Done"}}},
		},
	}
	exec, err := buildExecutor(openAIMock, ProviderCapabilities{SupportsOpenAIFunctions: true}, []lctools.Tool{&stubTool{}}, memory.NewConversationBuffer())
	if err != nil {
		t.Fatalf("buildExecutor OpenAI failed: %v", err)
	}
	out, err := chains.Run(context.Background(), exec, "hello")
	if err != nil {
		t.Fatalf("chains.Run OpenAI failed: %v", err)
	}
	if out != "Done" || !openAIMock.sawFunctions {
		t.Fatalf("expected Done with Functions passed, got out=%q sawFunctions=%v", out, openAIMock.sawFunctions)
	}

	// 2. ReAct fallback (Anthropic/Gemini) recovers from malformed output via WithParserErrorHandler
	reactMock := &mockLLM{
		responses: []*llms.ContentResponse{
			{Choices: []*llms.ContentChoice{{Content: "malformed output without AI prefix"}}},
			{Choices: []*llms.ContentChoice{{Content: "AI: recovered cleanly"}}},
		},
	}
	execReact, err := buildExecutor(reactMock, ProviderCapabilities{SupportsOpenAIFunctions: false}, []lctools.Tool{&stubTool{}}, memory.NewConversationBuffer())
	if err != nil {
		t.Fatalf("buildExecutor ReAct failed: %v", err)
	}
	outReact, err := chains.Run(context.Background(), execReact, "hello")
	if err != nil {
		t.Fatalf("chains.Run ReAct recovery failed: %v", err)
	}
	if strings.TrimSpace(outReact) != "recovered cleanly" || reactMock.calls != 2 {
		t.Fatalf("expected 'recovered cleanly' in 2 calls, got %q (%d calls)", outReact, reactMock.calls)
	}
}
