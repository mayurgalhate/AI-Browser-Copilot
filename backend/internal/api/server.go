package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"browser-copilot-backend/internal/agent"
	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	brtools "browser-copilot-backend/internal/tools"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

// Server holds injected dependencies for HTTP and WebSocket handlers.
type Server struct {
	cfg         *config.Config
	agentSvc    *agent.Service
	pg          *sql.DB
	rdb         *redis.Client
	toolsMgr    *brtools.SessionManager
	owners      *SessionOwnershipStore
	tickets     *WSTicketStore
	guard       *SessionGuard
	rateLimiter *RateLimiter
	metrics     *observability.Metrics

	clientsMu sync.Mutex
	clients   map[string]*WSClient
	upgrader  websocket.Upgrader
}

func NewServer(
	cfg *config.Config,
	agentSvc *agent.Service,
	pg *sql.DB,
	rdb *redis.Client,
	toolsMgr *brtools.SessionManager,
	owners *SessionOwnershipStore,
	tickets *WSTicketStore,
	guard *SessionGuard,
	rateLimiter *RateLimiter,
	metrics *observability.Metrics,
) *Server {
	s := &Server{
		cfg:         cfg,
		agentSvc:    agentSvc,
		pg:          pg,
		rdb:         rdb,
		toolsMgr:    toolsMgr,
		owners:      owners,
		tickets:     tickets,
		guard:       guard,
		rateLimiter: rateLimiter,
		metrics:     metrics,
		clients:     make(map[string]*WSClient),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				if cfg == nil {
					return false
				}
				return IsAllowedOrigin(r.Header.Get("Origin"), cfg.AllowedOrigins)
			},
		},
	}
	if s.toolsMgr != nil {
		s.toolsMgr.SendToBrowser = s.SendToBrowser
	}
	return s
}

func (s *Server) RegisterRoutes(r *gin.Engine) {
	r.Use(RequestIDMiddleware(s.metrics))

	r.GET("/health", s.HealthHandler)
	r.GET("/ready", s.ReadyHandler)
	r.GET("/ws", s.WsHandler)

	protected := r.Group("/")
	protected.Use(AuthMiddleware(s.cfg), RateLimitMiddleware(s.rateLimiter))
	{
		protected.POST("/auth/ws-ticket", s.WSTicketHandler)
		protected.POST("/chat", s.ChatHandler)
		protected.POST("/remember", s.RememberHandler)
		protected.POST("/remember/batch", s.RememberBatchHandler)
		protected.DELETE("/history/:session_id", s.HistoryClearHandler)
		protected.GET("/metrics", s.MetricsHandler)
	}
}

// RequestIDMiddleware attaches a correlation request_id to the request context and response headers,
// and records bounded HTTP 4xx/5xx error metrics.
func RequestIDMiddleware(metrics *observability.Metrics) gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		if reqID == "" || !validSessionIDRe.MatchString(reqID) {
			var b [8]byte
			_, _ = rand.Read(b[:])
			reqID = "req_" + hex.EncodeToString(b[:])
		}
		c.Writer.Header().Set("X-Request-ID", reqID)
		ctx := observability.WithRequestID(c.Request.Context(), reqID)
		c.Request = c.Request.WithContext(ctx)

		c.Next()

		status := c.Writer.Status()
		if status >= 500 {
			metrics.RecordAPIError("5xx")
		} else if status >= 400 {
			metrics.RecordAPIError("4xx")
		}
	}
}

func (s *Server) SendToBrowser(sessionID string, msg []byte) error {
	s.clientsMu.Lock()
	client, ok := s.clients[sessionID]
	s.clientsMu.Unlock()
	if !ok {
		return nil
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	return client.Conn.WriteMessage(websocket.TextMessage, msg)
}

func (s *Server) writeWSJSON(sessionID string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	s.clientsMu.Lock()
	client, ok := s.clients[sessionID]
	s.clientsMu.Unlock()
	if !ok {
		return errors.New("websocket client not connected")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	_ = client.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = client.Conn.SetWriteDeadline(time.Time{}) }()
	return client.Conn.WriteMessage(websocket.TextMessage, data)
}

func (s *Server) HealthHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) MetricsHandler(c *gin.Context) {
	c.JSON(http.StatusOK, s.metrics.SnapshotWithPools(s.pg, s.rdb))
}

func (s *Server) ReadyHandler(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readinessTimeout)
	defer cancel()

	pgStatus := "up"
	redisStatus := "up"
	ready := true

	if s.pg == nil {
		pgStatus = "not_initialized"
		ready = false
	} else if err := s.pg.PingContext(ctx); err != nil {
		pgStatus = "down"
		ready = false
	}

	if s.rdb == nil {
		redisStatus = "not_initialized"
		ready = false
	} else if err := s.rdb.Ping(ctx).Err(); err != nil {
		redisStatus = "down"
		ready = false
	}

	if !ready {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status":   "not_ready",
			"postgres": pgStatus,
			"redis":    redisStatus,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":   "ready",
		"postgres": pgStatus,
		"redis":    redisStatus,
	})
}

func (s *Server) verifySession(c *gin.Context, sessionID, clientID string) bool {
	if err := s.owners.BindOrVerify(sessionID, clientID); err != nil {
		if errors.Is(err, ErrInvalidSession) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return false
		}
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return false
	}
	return true
}

func (s *Server) WSTicketHandler(c *gin.Context) {
	var req WSTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	clientID := getClientID(c)
	if !s.verifySession(c, req.SessionID, clientID) {
		return
	}
	ticket, err := s.tickets.Issue(clientID, req.SessionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to issue ws ticket"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ticket": ticket, "expires_in_seconds": int(wsTicketTTL.Seconds())})
}

func (s *Server) ChatHandler(c *gin.Context) {
	var req ChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SessionID == "" {
		req.SessionID = "default_session"
	}
	if !s.verifySession(c, req.SessionID, getClientID(c)) {
		return
	}
	if !s.guard.TryAcquire(req.SessionID) {
		c.JSON(http.StatusConflict, gin.H{"error": "another request is already running for this session"})
		return
	}
	defer s.guard.Release(req.SessionID)

	ctx := observability.WithSessionID(c.Request.Context(), req.SessionID)
	res, err := s.agentSvc.RunAgent(ctx, req.SessionID, req.Message)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"response": res})
}

func (s *Server) HistoryClearHandler(c *gin.Context) {
	sessionID := c.Param("session_id")
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "session_id required"})
		return
	}
	if !s.verifySession(c, sessionID, getClientID(c)) {
		return
	}
	if err := s.rdb.Del(c.Request.Context(), sessionID).Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear history"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "history cleared", "session_id": sessionID})
}

func (s *Server) RememberHandler(c *gin.Context) {
	var req RememberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SessionID == "" {
		req.SessionID = "default_session"
	}
	if !s.verifySession(c, req.SessionID, getClientID(c)) {
		return
	}
	ctx := observability.WithSessionID(c.Request.Context(), req.SessionID)
	chunksCount, _, err := s.agentSvc.RememberPage(ctx, req.SessionID, req.URL, req.Title, req.Content)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "remembered", "url": req.URL, "chunks": chunksCount})
}

func (s *Server) RememberBatchHandler(c *gin.Context) {
	var req RememberBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SessionID == "" {
		req.SessionID = "default_session"
	}
	if !s.verifySession(c, req.SessionID, getClientID(c)) {
		return
	}
	ctx := observability.WithSessionID(c.Request.Context(), req.SessionID)
	indexed, skipped, err := s.agentSvc.RememberTabsBatch(ctx, req.SessionID, req.Tabs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "synced", "indexed": indexed, "skipped": skipped})
}

func (s *Server) WsHandler(c *gin.Context) {
	sessionID := c.Query("session_id")
	if sessionID == "" {
		sessionID = "default_session"
	}
	if err := ValidateSessionID(sessionID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var clientID string
	if ticket := c.Query("ticket"); ticket != "" {
		cid, ok := s.tickets.Consume(ticket, sessionID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired ws ticket"})
			return
		}
		clientID = cid
	} else {
		cid, status, errMsg := AuthenticateRequest(s.cfg, c.Request)
		if errMsg != "" {
			c.JSON(status, gin.H{"error": errMsg})
			return
		}
		clientID = cid
	}

	if err := s.owners.BindOrVerify(sessionID, clientID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	ws, err := s.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		observability.LoggerFromContext(c.Request.Context()).Error("Failed to upgrade WS", "error", err)
		return
	}

	client := &WSClient{SessionID: sessionID, Conn: ws}
	s.clientsMu.Lock()
	s.clients[sessionID] = client
	s.clientsMu.Unlock()

	connCtx, cancelConn := context.WithCancel(observability.WithSessionID(c.Request.Context(), sessionID))
	log := observability.LoggerFromContext(connCtx)
	log.Info("React Extension Connected")

	defer func() {
		cancelConn()
		s.clientsMu.Lock()
		delete(s.clients, sessionID)
		s.clientsMu.Unlock()
		ws.Close()
		log.Info("Extension Disconnected")
	}()

	ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		ws.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	go func() {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for range ticker.C {
			client.mu.Lock()
			err := client.Conn.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(10*time.Second))
			client.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()

	for {
		_, message, err := ws.ReadMessage()
		if err != nil {
			break
		}

		var envelope struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Text      string `json:"text"`
			Approved  bool   `json:"approved"`
			Result    string `json:"result"`
		}
		var query string
		var reqID string

		if err := json.Unmarshal(message, &envelope); err == nil && (envelope.Type != "" || envelope.RequestID != "") {
			switch envelope.Type {
			case "approval_response":
				if envelope.RequestID != "" {
					s.toolsMgr.ResolveApproval(sessionID, envelope.RequestID, envelope.Approved)
				}
				continue
			case "cancel_request":
				s.guard.Cancel(sessionID, envelope.RequestID)
				continue
			case "chat":
				query = envelope.Text
				reqID = envelope.RequestID
			default:
				if envelope.RequestID != "" {
					s.toolsMgr.ResolveAction(sessionID, envelope.RequestID, envelope.Result)
					continue
				}
				query = string(message)
			}
		} else {
			query = string(message)
		}

		if strings.TrimSpace(query) == "" {
			continue
		}

		if !s.rateLimiter.Allow(rateLimitKey(clientID, c.Request)) {
			s.metrics.RecordAPIError("ws")
			_ = s.writeWSJSON(sessionID, StreamEvent{
				Type:      "stream_error",
				RequestID: reqID,
				Error:     "Rate limit exceeded. Please wait a moment before sending another message.",
			})
			continue
		}

		if reqID == "" || !validSessionIDRe.MatchString(reqID) {
			var b [8]byte
			_, _ = rand.Read(b[:])
			reqID = "ws_" + hex.EncodeToString(b[:])
		}

		msgCtx, cancelMsg := context.WithCancel(observability.WithRequestID(connCtx, reqID))
		if !s.guard.TryAcquireWithCancel(sessionID, reqID, cancelMsg) {
			cancelMsg()
			s.metrics.RecordAPIError("ws")
			_ = s.writeWSJSON(sessionID, StreamEvent{
				Type:      "stream_error",
				RequestID: reqID,
				Error:     "Please wait: previous request is still running for this session.",
			})
			continue
		}

		if err := s.writeWSJSON(sessionID, StreamEvent{Type: "stream_start", RequestID: reqID}); err != nil {
			cancelMsg()
			s.guard.ReleaseRequest(sessionID, reqID)
			continue
		}

		ss := newStreamSession(
			reqID,
			defaultMaxStreamChunks,
			defaultMaxStreamBytes,
			func(ev StreamEvent) error { return s.writeWSJSON(sessionID, ev) },
			cancelMsg,
			s.metrics,
		)

		go func(q, id string) {
			defer cancelMsg()
			defer s.guard.ReleaseRequest(sessionID, id)

			res, err := s.agentSvc.RunAgentStream(msgCtx, sessionID, q, func(delta string) {
				ss.Enqueue(delta)
			})

			if connCtx.Err() != nil {
				ss.Finish("stream_cancelled", "", "")
				return
			}
			if err != nil {
				if errors.Is(err, context.Canceled) || msgCtx.Err() != nil {
					ss.Finish("stream_cancelled", "", "")
					return
				}
				s.metrics.RecordAPIError("ws")
				observability.LoggerFromContext(msgCtx).Error("Agent execution error", "error", err)
				ss.Finish("stream_error", "", err.Error())
				return
			}
			ss.Finish("stream_end", res, "")
		}(query, reqID)
	}
}
