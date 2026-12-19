package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/db"
	brtools "browser-copilot-backend/internal/tools"
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/memory"
)

const (
	maxHistoryTurns = 20
	sessionTTL      = 24 * time.Hour
)

type chatTurn struct {
	User string `json:"user"`
	AI   string `json:"ai"`
}

// NewGroqLLM creates an LLM client pointing to Groq via OpenAI provider
func NewGroqLLM() (*openai.LLM, error) {
	apiKey := config.AppConfig.GroqAPIKey
	baseURL := config.AppConfig.GroqBaseURL

	return openai.New(
		openai.WithBaseURL(baseURL),
		openai.WithToken(apiKey),
		openai.WithModel(config.AppConfig.GroqModel),
	)
}

// loadSessionMemory restores prior conversation turns for sessionID from Redis.
func loadSessionMemory(ctx context.Context, sessionID string) *memory.ConversationBuffer {
	mem := memory.NewConversationBuffer()
	if db.RDB == nil || sessionID == "" {
		return mem
	}

	raw, err := db.RDB.Get(ctx, sessionID).Result()
	if err != nil || raw == "" {
		return mem
	}

	var turns []chatTurn
	if err := json.Unmarshal([]byte(raw), &turns); err != nil {
		slog.Warn("Failed to unmarshal Redis session history", "session_id", sessionID, "error", err)
		return mem
	}

	for _, t := range turns {
		_ = mem.ChatHistory.AddUserMessage(ctx, t.User)
		_ = mem.ChatHistory.AddAIMessage(ctx, t.AI)
	}
	return mem
}

// saveSessionTurn appends the latest user/AI exchange to Redis with a rolling window.
func saveSessionTurn(ctx context.Context, sessionID, userMsg, aiMsg string) {
	if db.RDB == nil || sessionID == "" {
		return
	}

	var turns []chatTurn
	if raw, err := db.RDB.Get(ctx, sessionID).Result(); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &turns)
	}

	turns = append(turns, chatTurn{User: userMsg, AI: aiMsg})
	if len(turns) > maxHistoryTurns {
		turns = turns[len(turns)-maxHistoryTurns:]
	}

	data, err := json.Marshal(turns)
	if err != nil {
		return
	}
	if err := db.RDB.Set(ctx, sessionID, data, sessionTTL).Err(); err != nil {
		slog.Warn("Failed to persist session history to Redis", "session_id", sessionID, "error", err)
	}
}

// RunAgent executes a query using the agent with tools
func RunAgent(ctx context.Context, sessionID, query string) (string, error) {
	llm, err := NewGroqLLM()
	if err != nil {
		return "", err
	}

	browserTools := brtools.CreateBrowserTools(sessionID)
	mem := loadSessionMemory(ctx, sessionID)

	augmentedQuery := query
	if strings.HasPrefix(query, "[ASK MODE]") {
		if ragDocs, ragErr := SearchRelevantPagesForSession(ctx, sessionID, strings.TrimPrefix(query, "[ASK MODE]"), 3); ragErr == nil && len(ragDocs) > 0 {
			augmentedQuery = fmt.Sprintf("%s\n\n[Relevant Browsing History Context]:\n%s", query, strings.Join(ragDocs, "\n---\n"))
		}
	} else if strings.HasPrefix(query, "[ACT MODE]") {
		augmentedQuery = fmt.Sprintf(
			"%s\n\n[Instruction: You are in ACT MODE. Never fabricate search results or URLs. Use the browser tools (extract_elements, fill_input, click_element, navigate, scroll) to act on the real page.]",
			query,
		)
	}

	fnAgent := agents.NewOpenAIFunctionsAgent(
		llm,
		browserTools,
		agents.NewOpenAIOption().WithSystemMessage(
			"You are AI Browser Copilot inside a Chrome extension. "+
				"NEVER claim you navigated, clicked, filled an input, or searched unless you actually called the corresponding browser tool and observed its result. "+
				"In [ACT MODE], you MUST use tools: call extract_elements first to get element IDs, then fill_input and click_element (or navigate directly to a search URL when appropriate). "+
				"In [ASK MODE], use extract_content to read the active tab or answer using the provided browsing history context.",
		),
	)
	executor := agents.NewExecutor(
		fnAgent,
		agents.WithMemory(mem),
		agents.WithMaxIterations(10),
	)

	res, err := chains.Run(ctx, executor, augmentedQuery, chains.WithMaxTokens(2048))
	if err == nil && res != "" {
		saveSessionTurn(ctx, sessionID, query, res)
	}
	return res, err
}
