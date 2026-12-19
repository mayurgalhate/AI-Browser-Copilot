package agent

import (
	"context"
	"os"
	"testing"

	"browser-copilot-backend/internal/config"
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
