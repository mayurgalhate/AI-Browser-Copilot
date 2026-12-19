package config

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv         string
	APIAuthToken   string
	AllowedOrigins []string
	RateLimitRPM   int

	LLMProvider string
	LLMAPIKey   string
	LLMBaseURL  string
	LLMModel    string

	// Backward-compatible Groq fields
	GroqAPIKey  string
	GroqBaseURL string
	GroqModel   string

	DBURL             string
	DBMaxOpenConns    int
	DBMaxIdleConns    int
	DBConnMaxLifetime time.Duration
	RedisURL          string
	RedisPoolSize     int
	Port              string
}

var AppConfig *Config

func LoadConfig() {
	_ = godotenv.Load() // Ignore error if .env doesn't exist (e.g. in prod)

	provider := strings.ToLower(strings.TrimSpace(getEnvOrDefault("LLM_PROVIDER", "groq")))
	appEnv := strings.ToLower(strings.TrimSpace(getEnvOrDefault("APP_ENV", "development")))
	groqKey := os.Getenv("GROQ_API_KEY")
	groqURL := getEnvOrDefault("GROQ_BASE_URL", "https://api.groq.com/openai/v1")
	groqModel := getEnvOrDefault("GROQ_MODEL", "openai/gpt-oss-120b")

	// Pool defaults are configurable starting points, not benchmark-derived.
	dbMaxOpen := parseIntEnv("DB_MAX_OPEN_CONNS", 25)
	dbMaxIdle := parseIntEnv("DB_MAX_IDLE_CONNS", 10)
	if dbMaxIdle > dbMaxOpen {
		dbMaxIdle = dbMaxOpen
	}
	dbConnLife := parseDurationEnv("DB_CONN_MAX_LIFETIME", 5*time.Minute)
	redisPool := parseIntEnv("REDIS_POOL_SIZE", 25)

	AppConfig = &Config{
		AppEnv:            appEnv,
		APIAuthToken:      strings.TrimSpace(os.Getenv("API_AUTH_TOKEN")),
		AllowedOrigins:    parseAllowedOrigins(os.Getenv("ALLOWED_ORIGINS"), appEnv),
		RateLimitRPM:      parseIntEnv("RATE_LIMIT_RPM", 60),
		LLMProvider:       provider,
		LLMAPIKey:         resolveAPIKey(provider, groqKey),
		LLMBaseURL:        resolveBaseURL(provider, groqURL),
		LLMModel:          resolveModel(provider, groqModel),
		GroqAPIKey:        groqKey,
		GroqBaseURL:       groqURL,
		GroqModel:         groqModel,
		DBURL:             getEnvOrDefault("DB_URL", "postgres://user:password@localhost:5432/copilot?sslmode=disable"),
		DBMaxOpenConns:    dbMaxOpen,
		DBMaxIdleConns:    dbMaxIdle,
		DBConnMaxLifetime: dbConnLife,
		RedisURL:          getEnvOrDefault("REDIS_URL", "localhost:6379"),
		RedisPoolSize:     redisPool,
		Port:              getEnvOrDefault("PORT", "8080"),
	}

	if AppConfig.LLMAPIKey == "" && AppConfig.LLMProvider != "ollama" {
		slog.Warn("LLM API key is not set. LLM features will fail.", "provider", AppConfig.LLMProvider)
	}
}

func resolveAPIKey(provider, groqKey string) string {
	if key := os.Getenv("LLM_API_KEY"); key != "" {
		return key
	}
	switch provider {
	case "groq":
		return groqKey
	case "openai":
		return os.Getenv("OPENAI_API_KEY")
	case "anthropic":
		return os.Getenv("ANTHROPIC_API_KEY")
	case "gemini":
		if key := os.Getenv("GEMINI_API_KEY"); key != "" {
			return key
		}
		return os.Getenv("GOOGLE_API_KEY")
	case "openrouter":
		return os.Getenv("OPENROUTER_API_KEY")
	case "ollama":
		return getEnvOrDefault("OLLAMA_API_KEY", "ollama")
	default:
		return ""
	}
}

func resolveBaseURL(provider, groqURL string) string {
	if url := os.Getenv("LLM_BASE_URL"); url != "" {
		return url
	}
	switch provider {
	case "groq":
		return groqURL
	case "openai":
		return os.Getenv("OPENAI_BASE_URL")
	case "openrouter":
		return getEnvOrDefault("OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1")
	case "ollama":
		return getEnvOrDefault("OLLAMA_BASE_URL", "http://localhost:11434/v1")
	default:
		return ""
	}
}

func resolveModel(provider, groqModel string) string {
	if model := os.Getenv("LLM_MODEL"); model != "" {
		return model
	}
	switch provider {
	case "groq":
		return groqModel
	case "openai":
		return "gpt-4o-mini"
	case "anthropic":
		return "claude-3-5-sonnet-latest"
	case "gemini":
		return "gemini-2.5-flash"
	case "openrouter":
		return "openai/gpt-4o-mini"
	case "ollama":
		return "llama3.2"
	default:
		return ""
	}
}

func getEnvOrDefault(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func parseIntEnv(key string, fallback int) int {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	n, err := strconv.Atoi(val)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func parseDurationEnv(key string, fallback time.Duration) time.Duration {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	d, err := time.ParseDuration(val)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func parseAllowedOrigins(raw, appEnv string) []string {
	var origins []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	if len(origins) == 0 && appEnv == "development" {
		return []string{"chrome-extension://*", "http://localhost:*", "http://127.0.0.1:*"}
	}
	return origins
}
