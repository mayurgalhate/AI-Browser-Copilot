package agent

import (
	"context"
	"os"
	"testing"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	"github.com/joho/godotenv"
)

func TestNewGroqLLM(t *testing.T) {
	// Load test environment if available
	_ = godotenv.Load("../../.env")

	// Load the config explicitly since the test bypasses main.go
	config.LoadConfig()

	if config.AppConfig.GroqAPIKey == "" {
		t.Skip("Skipping test: GROQ_API_KEY is not set")
	}

	llm, err := NewGroqLLM()
	if err != nil {
		t.Fatalf("Failed to initialize Groq LLM: %v", err)
	}
	if llm == nil {
		t.Fatal("Expected LLM instance, got nil")
	}
}

func TestAgentInitialization(t *testing.T) {
	if os.Getenv("RUN_LIVE_LLM_TESTS") != "1" {
		t.Skip("Skipping live integration test: set RUN_LIVE_LLM_TESTS=1 to run")
	}

	_ = godotenv.Load("../../../.env")
	config.LoadConfig()

	if config.AppConfig.LLMAPIKey == "" && config.AppConfig.LLMProvider != "ollama" {
		t.Skip("Skipping live integration test: LLM API key is not set")
	}

	res, err := RunAgent(context.Background(), "test-session-live", "[ASK MODE] Reply with the single word: ok")
	if err != nil {
		t.Fatalf("Live agent call failed: %v", err)
	}
	if res == "" {
		t.Fatal("Expected non-empty response from live agent")
	}
}

func TestAgentLiveStreaming(t *testing.T) {
	if os.Getenv("RUN_LIVE_LLM_TESTS") != "1" {
		t.Skip("Skipping live streaming test: set RUN_LIVE_LLM_TESTS=1 to run")
	}

	_ = godotenv.Load("../../../.env")
	config.LoadConfig()

	if config.AppConfig.LLMAPIKey == "" && config.AppConfig.LLMProvider != "ollama" {
		t.Skip("Skipping live streaming test: LLM API key is not set")
	}

	metrics := observability.NewMetrics()
	svc := NewService(config.AppConfig, nil, nil, nil, metrics)

	var chunks int
	var streamed string
	res, err := svc.RunAgentStream(context.Background(), "test-session-live-stream", "[ASK MODE] Count from 1 to 3 in words.", func(delta string) {
		chunks++
		streamed += delta
	})
	if err != nil {
		t.Fatalf("Live streaming call failed: %v", err)
	}
	if res == "" || chunks == 0 || streamed == "" {
		t.Fatalf("Expected streamed chunks and non-empty response, got chunks=%d res=%q", chunks, res)
	}
	snap := metrics.Snapshot()
	if snap.LLM.TTFTCount != 1 {
		t.Fatalf("expected TTFTCount=1, got %d", snap.LLM.TTFTCount)
	}
}
