package config

import "testing"

func clearLLMEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"LLM_PROVIDER", "LLM_API_KEY", "LLM_BASE_URL", "LLM_MODEL",
		"GROQ_API_KEY", "GROQ_BASE_URL", "GROQ_MODEL",
		"OPENAI_API_KEY", "OPENAI_BASE_URL",
		"ANTHROPIC_API_KEY",
		"GEMINI_API_KEY", "GOOGLE_API_KEY",
		"OPENROUTER_API_KEY", "OPENROUTER_BASE_URL",
		"OLLAMA_API_KEY", "OLLAMA_BASE_URL",
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}
}

func TestLoadConfig_GroqBackwardCompatibility(t *testing.T) {
	clearLLMEnv(t)
	t.Setenv("GROQ_API_KEY", "gsk_legacy")
	t.Setenv("GROQ_MODEL", "llama-3.1-8b-instant")

	LoadConfig()

	if AppConfig.LLMProvider != "groq" {
		t.Fatalf("expected default provider groq, got %q", AppConfig.LLMProvider)
	}
	if AppConfig.LLMAPIKey != "gsk_legacy" {
		t.Fatalf("expected GROQ_API_KEY fallback, got %q", AppConfig.LLMAPIKey)
	}
	if AppConfig.LLMModel != "llama-3.1-8b-instant" {
		t.Fatalf("expected GROQ_MODEL fallback, got %q", AppConfig.LLMModel)
	}
	if AppConfig.LLMBaseURL != "https://api.groq.com/openai/v1" {
		t.Fatalf("expected default Groq base URL, got %q", AppConfig.LLMBaseURL)
	}
}

func TestLoadConfig_PrecedenceAndProviderDefaults(t *testing.T) {
	clearLLMEnv(t)
	t.Setenv("LLM_PROVIDER", "gemini")
	t.Setenv("GOOGLE_API_KEY", "google_fallback")
	t.Setenv("GEMINI_API_KEY", "gemini_primary")
	t.Setenv("LLM_API_KEY", "unified_override")
	t.Setenv("LLM_MODEL", "custom-model")
	t.Setenv("LLM_BASE_URL", "https://custom.endpoint/v1")

	LoadConfig()

	if AppConfig.LLMAPIKey != "unified_override" {
		t.Fatalf("expected LLM_API_KEY to override provider keys, got %q", AppConfig.LLMAPIKey)
	}
	if AppConfig.LLMModel != "custom-model" {
		t.Fatalf("expected LLM_MODEL override, got %q", AppConfig.LLMModel)
	}
	if AppConfig.LLMBaseURL != "https://custom.endpoint/v1" {
		t.Fatalf("expected LLM_BASE_URL override, got %q", AppConfig.LLMBaseURL)
	}

	// Verify GEMINI_API_KEY > GOOGLE_API_KEY when LLM_API_KEY is unset
	t.Setenv("LLM_API_KEY", "")
	LoadConfig()
	if AppConfig.LLMAPIKey != "gemini_primary" {
		t.Fatalf("expected GEMINI_API_KEY over GOOGLE_API_KEY, got %q", AppConfig.LLMAPIKey)
	}

	t.Setenv("GEMINI_API_KEY", "")
	LoadConfig()
	if AppConfig.LLMAPIKey != "google_fallback" {
		t.Fatalf("expected GOOGLE_API_KEY fallback, got %q", AppConfig.LLMAPIKey)
	}
}

func TestLoadConfig_PoolDefaultsAndValidation(t *testing.T) {
	clearLLMEnv(t)
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	t.Setenv("DB_CONN_MAX_LIFETIME", "")
	t.Setenv("REDIS_POOL_SIZE", "")

	LoadConfig()
	if AppConfig.DBMaxOpenConns != 25 || AppConfig.DBMaxIdleConns != 10 || AppConfig.RedisPoolSize != 25 {
		t.Fatalf("unexpected default pool settings: %+v", AppConfig)
	}

	// Idle conns must be clamped to max open conns
	t.Setenv("DB_MAX_OPEN_CONNS", "5")
	t.Setenv("DB_MAX_IDLE_CONNS", "20")
	t.Setenv("DB_CONN_MAX_LIFETIME", "invalid")
	LoadConfig()
	if AppConfig.DBMaxOpenConns != 5 || AppConfig.DBMaxIdleConns != 5 {
		t.Fatalf("expected DBMaxIdleConns clamped to 5, got open=%d idle=%d", AppConfig.DBMaxOpenConns, AppConfig.DBMaxIdleConns)
	}
}
