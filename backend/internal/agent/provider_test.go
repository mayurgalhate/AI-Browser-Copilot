package agent

import (
	"context"
	"strings"
	"testing"

	"browser-copilot-backend/internal/config"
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
			name: "ollama valid without external key",
			cfg: &config.Config{
				LLMProvider: "ollama",
				LLMAPIKey:   "ollama",
				LLMBaseURL:  "http://localhost:11434/v1",
				LLMModel:    "llama3.2",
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
