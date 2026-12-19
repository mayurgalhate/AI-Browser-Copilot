package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"browser-copilot-backend/internal/agent"
	"browser-copilot-backend/internal/db"
	"github.com/gin-gonic/gin"
)

const readinessTimeout = 2 * time.Second

type ChatRequest struct {
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
	Mode      string `json:"mode"` // "ask" or "act"
}

type RememberRequest struct {
	SessionID string `json:"session_id"`
	URL       string `json:"url" binding:"required"`
	Title     string `json:"title"`
	Content   string `json:"content" binding:"required"`
}

type RememberBatchRequest struct {
	SessionID string              `json:"session_id"`
	Tabs      []agent.TabDocument `json:"tabs" binding:"required"`
}

type WSTicketRequest struct {
	SessionID string `json:"session_id" binding:"required"`
}

// HealthHandler returns fast liveness status.
func HealthHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ReadyHandler checks PostgreSQL and Redis readiness with a bounded timeout.
func ReadyHandler(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readinessTimeout)
	defer cancel()

	pgStatus := "up"
	redisStatus := "up"
	ready := true

	if db.PG == nil {
		pgStatus = "not_initialized"
		ready = false
	} else if err := db.PG.PingContext(ctx); err != nil {
		pgStatus = "down"
		ready = false
	}

	if db.RDB == nil {
		redisStatus = "not_initialized"
		ready = false
	} else if err := db.RDB.Ping(ctx).Err(); err != nil {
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

// WSTicketHandler issues a short-lived, single-use WebSocket ticket bound to client_id and session_id.
func WSTicketHandler(c *gin.Context) {
	var req WSTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	clientID := getClientID(c)
	if !verifySessionOwnership(c, req.SessionID, clientID) {
		return
	}

	ticket, err := GlobalWSTickets.Issue(clientID, req.SessionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to issue ws ticket"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ticket": ticket, "expires_in_seconds": int(wsTicketTTL.Seconds())})
}

func verifySessionOwnership(c *gin.Context, sessionID, clientID string) bool {
	if err := GlobalSessionOwners.BindOrVerify(sessionID, clientID); err != nil {
		if errors.Is(err, ErrInvalidSession) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return false
		}
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return false
	}
	return true
}

// ChatHandler handles AI requests
func ChatHandler(c *gin.Context) {
	var req ChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.SessionID == "" {
		req.SessionID = "default_session"
	}
	if !verifySessionOwnership(c, req.SessionID, getClientID(c)) {
		return
	}
	if !GlobalSessionGuard.TryAcquire(req.SessionID) {
		c.JSON(http.StatusConflict, gin.H{"error": "another request is already running for this session"})
		return
	}
	defer GlobalSessionGuard.Release(req.SessionID)

	res, err := agent.RunAgent(c.Request.Context(), req.SessionID, req.Message)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"response": res})
}

// HistoryClearHandler clears the Redis session state
func HistoryClearHandler(c *gin.Context) {
	sessionID := c.Param("session_id")
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "session_id required"})
		return
	}
	if !verifySessionOwnership(c, sessionID, getClientID(c)) {
		return
	}

	err := db.RDB.Del(c.Request.Context(), sessionID).Err()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear history"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "history cleared", "session_id": sessionID})
}

// RememberHandler indexes a webpage and its embeddings into PostgreSQL (pgvector)
func RememberHandler(c *gin.Context) {
	var req RememberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SessionID == "" {
		req.SessionID = "default_session"
	}
	if !verifySessionOwnership(c, req.SessionID, getClientID(c)) {
		return
	}

	chunksCount, _, err := agent.RememberPageForSession(c.Request.Context(), req.SessionID, req.URL, req.Title, req.Content)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "remembered", "url": req.URL, "chunks": chunksCount})
}

// RememberBatchHandler indexes multiple open tabs into PostgreSQL (pgvector) for a session
func RememberBatchHandler(c *gin.Context) {
	var req RememberBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.SessionID == "" {
		req.SessionID = "default_session"
	}
	if !verifySessionOwnership(c, req.SessionID, getClientID(c)) {
		return
	}

	indexed, skipped, err := agent.RememberTabsBatch(c.Request.Context(), req.SessionID, req.Tabs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "synced", "indexed": indexed, "skipped": skipped})
}
