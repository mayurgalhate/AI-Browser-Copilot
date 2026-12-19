package agent

import (
	"context"
	"fmt"
	"strings"

	"browser-copilot-backend/internal/config"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/anthropic"
	"github.com/tmc/langchaingo/llms/googleai"
	"github.com/tmc/langchaingo/llms/openai"
)

// ProviderCapabilities describes how a provider integrates with LangChainGo agents.
type ProviderCapabilities struct {
	SupportsOpenAIFunctions bool
	SupportsStreaming       bool
}

// NewLLM constructs a provider-agnostic llms.Model from cfg along with its capabilities.
func NewLLM(ctx context.Context, cfg *config.Config) (llms.Model, ProviderCapabilities, error) {
	if cfg == nil {
		return nil, ProviderCapabilities{}, fmt.Errorf("config is nil")
	}

	provider := strings.ToLower(strings.TrimSpace(cfg.LLMProvider))
	if provider == "" {
		provider = "groq"
	}

	switch provider {
	case "groq", "openai", "openrouter", "ollama":
		if provider != "ollama" && strings.TrimSpace(cfg.LLMAPIKey) == "" {
			return nil, ProviderCapabilities{}, fmt.Errorf("%s provider requires an API key (set LLM_API_KEY or provider-specific key)", provider)
		}
		baseURL := cfg.LLMBaseURL
		model := cfg.LLMModel
		token := cfg.LLMAPIKey
		if provider == "ollama" {
			if baseURL == "" {
				baseURL = "http://localhost:11434/v1"
			}
			if model == "" {
				model = "llama3.2"
			}
			if token == "" {
				token = "ollama"
			}
		}
		llm, err := newOpenAICompatibleLLM(baseURL, token, model)
		if err != nil {
			return nil, ProviderCapabilities{}, fmt.Errorf("init %s llm: %w", provider, err)
		}
		return llm, ProviderCapabilities{SupportsOpenAIFunctions: true, SupportsStreaming: true}, nil

	case "anthropic":
		if strings.TrimSpace(cfg.LLMAPIKey) == "" {
			return nil, ProviderCapabilities{}, fmt.Errorf("anthropic provider requires ANTHROPIC_API_KEY or LLM_API_KEY")
		}
		opts := []anthropic.Option{
			anthropic.WithToken(cfg.LLMAPIKey),
			anthropic.WithModel(cfg.LLMModel),
		}
		if cfg.LLMBaseURL != "" {
			opts = append(opts, anthropic.WithBaseURL(cfg.LLMBaseURL))
		}
		llm, err := anthropic.New(opts...)
		if err != nil {
			return nil, ProviderCapabilities{}, fmt.Errorf("init anthropic llm: %w", err)
		}
		// langchaingo v0.1.14 anthropic driver reads opts.Tools, not opts.Functions used by OpenAIFunctionsAgent.
		return llm, ProviderCapabilities{SupportsOpenAIFunctions: false, SupportsStreaming: true}, nil

	case "gemini":
		if strings.TrimSpace(cfg.LLMAPIKey) == "" {
			return nil, ProviderCapabilities{}, fmt.Errorf("gemini provider requires GEMINI_API_KEY or LLM_API_KEY")
		}
		llm, err := googleai.New(
			ctx,
			googleai.WithAPIKey(cfg.LLMAPIKey),
			googleai.WithDefaultModel(cfg.LLMModel),
		)
		if err != nil {
			return nil, ProviderCapabilities{}, fmt.Errorf("init gemini llm: %w", err)
		}
		// langchaingo v0.1.14 googleai driver reads opts.Tools, not opts.Functions used by OpenAIFunctionsAgent.
		return llm, ProviderCapabilities{SupportsOpenAIFunctions: false, SupportsStreaming: true}, nil

	default:
		return nil, ProviderCapabilities{}, fmt.Errorf("unsupported LLM_PROVIDER %q (supported: groq, openai, anthropic, gemini, openrouter, ollama)", provider)
	}
}

func newOpenAICompatibleLLM(baseURL, token, model string) (llms.Model, error) {
	opts := []openai.Option{}
	if token != "" {
		opts = append(opts, openai.WithToken(token))
	}
	if model != "" {
		opts = append(opts, openai.WithModel(model))
	}
	if baseURL != "" {
		opts = append(opts, openai.WithBaseURL(baseURL))
	}
	return openai.New(opts...)
}
