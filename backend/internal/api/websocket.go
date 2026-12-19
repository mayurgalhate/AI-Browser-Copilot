package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"browser-copilot-backend/internal/agent"
	"browser-copilot-backend/internal/config"
	brtools "browser-copilot-backend/internal/tools"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	// pingInterval is how often the server sends a ping to keep the connection alive
	pingInterval = 20 * time.Second
	// pongWait is how long the server waits for a pong before closing the connection
	pongWait = 60 * time.Second
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		if config.AppConfig == nil {
			return false
		}
		return IsAllowedOrigin(r.Header.Get("Origin"), config.AppConfig.AllowedOrigins)
	},
}

var GlobalRateLimiter = NewRateLimiter(60, 15)

// WSClient represents a connected extension
type WSClient struct {
	SessionID string
	Conn      *websocket.Conn
	mu        sync.Mutex
}

var (
	clients   = make(map[string]*WSClient)
	clientsMu sync.Mutex
)

func init() {
	// Set the SendToBrowser function for the tools package
	brtools.GlobalSessionManager.SendToBrowser = func(sessionID string, msg []byte) error {
		clientsMu.Lock()
		client, ok := clients[sessionID]
		clientsMu.Unlock()

		if !ok {
			return nil
		}

		client.mu.Lock()
		defer client.mu.Unlock()
		return client.Conn.WriteMessage(websocket.TextMessage, msg)
	}
}

// WsHandler handles WebSocket connections
func WsHandler(c *gin.Context) {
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
		cid, ok := GlobalWSTickets.Consume(ticket, sessionID)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired ws ticket"})
			return
		}
		clientID = cid
	} else {
		cid, status, errMsg := AuthenticateRequest(config.AppConfig, c.Request)
		if errMsg != "" {
			c.JSON(status, gin.H{"error": errMsg})
			return
		}
		clientID = cid
	}

	if err := GlobalSessionOwners.BindOrVerify(sessionID, clientID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		slog.Error("Failed to upgrade WS", "error", err)
		return
	}

	client := &WSClient{
		SessionID: sessionID,
		Conn:      ws,
	}

	clientsMu.Lock()
	clients[sessionID] = client
	clientsMu.Unlock()

	slog.Info("🟢 React Extension Connected!", "session_id", sessionID)

	connCtx, cancelConn := context.WithCancel(context.Background())

	defer func() {
		cancelConn()
		clientsMu.Lock()
		delete(clients, sessionID)
		clientsMu.Unlock()
		ws.Close()
		slog.Info("🔴 Extension Disconnected", "session_id", sessionID)
	}()

	// Set pong handler: each received pong resets the read deadline
	ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		ws.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	// Start a goroutine that sends pings every pingInterval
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

		// Parse structured messages from browser (approval_response or action_response)
		var appr brtools.ApprovalResponse
		if err := json.Unmarshal(message, &appr); err == nil && appr.Type == "approval_response" && appr.RequestID != "" {
			brtools.GlobalSessionManager.ResolveApproval(sessionID, appr.RequestID, appr.Approved)
			continue
		}

		var resp brtools.ActionResponse
		if err := json.Unmarshal(message, &resp); err == nil && resp.RequestID != "" {
			// This is a tool response
			brtools.GlobalSessionManager.ResolveAction(sessionID, resp.RequestID, resp.Result)
		} else {
			// Plain message, maybe chat or connection initialization
			msgStr := string(message)
			slog.Info("Received WS chat message", "msg", msgStr, "session_id", sessionID)

			if !GlobalRateLimiter.Allow(rateLimitKey(clientID, c.Request)) {
				client.mu.Lock()
				client.Conn.WriteMessage(websocket.TextMessage, []byte("⚠️ Rate limit exceeded. Please wait a moment before sending another message."))
				client.mu.Unlock()
				continue
			}

			if !GlobalSessionGuard.TryAcquire(sessionID) {
				client.mu.Lock()
				client.Conn.WriteMessage(websocket.TextMessage, []byte("⚠️ Please wait: previous request is still running for this session."))
				client.mu.Unlock()
				continue
			}

			go func(query string) {
				defer GlobalSessionGuard.Release(sessionID)
				res, err := agent.RunAgent(connCtx, sessionID, query)

				client.mu.Lock()
				defer client.mu.Unlock()

				if err != nil {
					slog.Error("Agent Error", "error", err)
					client.Conn.WriteMessage(websocket.TextMessage, []byte("⚠️ Error: "+err.Error()))
					return
				}
				client.Conn.WriteMessage(websocket.TextMessage, []byte(res))
			}(msgStr)
		}
	}
}
