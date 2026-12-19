package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	brtools "browser-copilot-backend/internal/tools"
	"github.com/redis/go-redis/v9"
	"github.com/tmc/langchaingo/callbacks"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/memory"
)

// Service encapsulates agent, memory, RAG, and tool dependencies for DI.
type Service struct {
	cfg      *config.Config
	pg       *sql.DB
	rdb      *redis.Client
	toolsMgr *brtools.SessionManager
	metrics  *observability.Metrics
}

func NewService(
	cfg *config.Config,
	pg *sql.DB,
	rdb *redis.Client,
	toolsMgr *brtools.SessionManager,
	metrics *observability.Metrics,
) *Service {
	if toolsMgr == nil {
		toolsMgr = brtools.GlobalSessionManager
	}
	return &Service{
		cfg:      cfg,
		pg:       pg,
		rdb:      rdb,
		toolsMgr: toolsMgr,
		metrics:  metrics,
	}
}

func (s *Service) RunAgent(ctx context.Context, sessionID, query string) (string, error) {
	return s.RunAgentStream(ctx, sessionID, query, nil)
}

func (s *Service) RunAgentStream(ctx context.Context, sessionID, query string, onChunk func(string)) (string, error) {
	ctx = observability.WithSessionID(ctx, sessionID)
	log := observability.LoggerFromContext(ctx)

	llm, caps, err := NewLLM(ctx, s.cfg)
	if err != nil {
		s.metrics.RecordLLMCall(0, err, nil)
		return "", err
	}

	browserTools := brtools.CreateBrowserToolsForManager(s.toolsMgr, sessionID)
	mem := loadSessionMemoryFromRedis(ctx, s.rdb, sessionID)

	augmentedQuery := query
	if strings.HasPrefix(query, "[ASK MODE]") {
		if ragDocs, ragErr := s.SearchRelevantPages(ctx, sessionID, strings.TrimPrefix(query, "[ASK MODE]"), 3); ragErr == nil && len(ragDocs) > 0 {
			augmentedQuery = fmt.Sprintf("%s\n\n[Relevant Browsing History Context]:\n%s", query, strings.Join(ragDocs, "\n---\n"))
		}
	} else if strings.HasPrefix(query, "[ACT MODE]") {
		augmentedQuery = fmt.Sprintf(
			"%s\n\n[Instruction: You are in ACT MODE. Never fabricate search results or URLs. Use the browser tools (extract_elements, fill_input, click_element, navigate, scroll) to act on the real page.]",
			query,
		)
	}

	executor, err := buildExecutor(llm, caps, browserTools, mem)
	if err != nil {
		s.metrics.RecordLLMCall(0, err, nil)
		return "", err
	}

	usageCb := &tokenUsageCallback{}
	callOpts := []chains.ChainCallOption{
		chains.WithMaxTokens(2048),
		chains.WithCallback(usageCb),
	}

	reqStart := time.Now()
	isActMode := strings.HasPrefix(query, "[ACT MODE]")
	canSafeStream := onChunk != nil && caps.SupportsStreaming && caps.SupportsOpenAIFunctions && !isActMode
	if onChunk != nil && !canSafeStream {
		s.metrics.RecordStreamingFallback()
	}
	if canSafeStream {
		var ttftOnce sync.Once
		callOpts = append(callOpts, chains.WithStreamingFunc(func(_ context.Context, chunk []byte) error {
			if len(chunk) == 0 {
				return nil
			}
			ttftOnce.Do(func() {
				s.metrics.RecordTTFT(time.Since(reqStart))
			})
			onChunk(string(chunk))
			return nil
		}))
	}

	start := time.Now()
	res, err := chains.Run(ctx, executor, augmentedQuery, callOpts...)
	duration := time.Since(start)

	s.metrics.RecordLLMCall(duration, err, usageCb.usage)
	if err != nil {
		log.Error("Agent execution failed", "duration_ms", duration.Milliseconds(), "error", err)
		return res, err
	}

	log.Info("Agent execution completed", "duration_ms", duration.Milliseconds())
	if res != "" {
		saveSessionTurnToRedis(ctx, s.rdb, sessionID, query, res)
	}
	return res, nil
}

func (s *Service) RememberPage(ctx context.Context, sessionID, url, title, content string) (int, bool, error) {
	return rememberPageTx(ctx, s.pg, sessionID, url, title, content)
}

func (s *Service) RememberTabsBatch(ctx context.Context, sessionID string, docs []TabDocument) (int, int, error) {
	return rememberTabsBatchDB(ctx, s.pg, sessionID, docs)
}

func (s *Service) SearchRelevantPages(ctx context.Context, sessionID, query string, limit int) ([]string, error) {
	start := time.Now()
	res, err := searchRelevantPagesDB(ctx, s.pg, sessionID, query, limit)
	s.metrics.RecordRAGQuery(time.Since(start), err)
	return res, err
}

func loadSessionMemoryFromRedis(ctx context.Context, rdb *redis.Client, sessionID string) *memory.ConversationBuffer {
	mem := memory.NewConversationBuffer()
	if rdb == nil || sessionID == "" {
		return mem
	}

	raw, err := rdb.Get(ctx, sessionID).Result()
	if err != nil || raw == "" {
		return mem
	}

	var turns []chatTurn
	if err := json.Unmarshal([]byte(raw), &turns); err != nil {
		observability.LoggerFromContext(ctx).Warn("Failed to unmarshal Redis session history", "error", err)
		return mem
	}

	for _, t := range turns {
		_ = mem.ChatHistory.AddUserMessage(ctx, t.User)
		_ = mem.ChatHistory.AddAIMessage(ctx, t.AI)
	}
	return mem
}

func saveSessionTurnToRedis(ctx context.Context, rdb *redis.Client, sessionID, userMsg, aiMsg string) {
	if rdb == nil || sessionID == "" {
		return
	}

	var turns []chatTurn
	if raw, err := rdb.Get(ctx, sessionID).Result(); err == nil && raw != "" {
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
	if err := rdb.Set(ctx, sessionID, data, sessionTTL).Err(); err != nil {
		observability.LoggerFromContext(ctx).Warn("Failed to persist session history to Redis", "error", err)
	}
}

type tokenUsageCallback struct {
	callbacks.SimpleHandler
	usage *observability.TokenUsage
}

func (c *tokenUsageCallback) HandleLLMGenerateContentEnd(_ context.Context, res *llms.ContentResponse) {
	if res == nil || len(res.Choices) == 0 {
		return
	}
	info := res.Choices[0].GenerationInfo
	if len(info) == 0 {
		return
	}
	prompt, hasP := extractInt64(info, "PromptTokens")
	comp, hasC := extractInt64(info, "CompletionTokens")
	total, hasT := extractInt64(info, "TotalTokens")
	if !hasP && !hasC && !hasT {
		return
	}
	if !hasT {
		total = prompt + comp
	}
	if c.usage == nil {
		c.usage = &observability.TokenUsage{}
	}
	c.usage.PromptTokens += prompt
	c.usage.CompletionTokens += comp
	c.usage.TotalTokens += total
}

func extractInt64(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	default:
		return 0, false
	}
}
