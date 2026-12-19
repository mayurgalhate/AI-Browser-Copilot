package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"browser-copilot-backend/internal/agent"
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
	CheckOrigin: func(r *http.Request) bool { return true },
}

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
	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		slog.Error("Failed to upgrade WS", "error", err)
		return
	}

	// For simplicity, we use a single session ID or get from query param
	sessionID := c.Query("session_id")
	if sessionID == "" {
		sessionID = "default_session"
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
			brtools.GlobalSessionManager.ResolveApproval(appr.RequestID, appr.Approved)
			continue
		}

		var resp brtools.ActionResponse
		if err := json.Unmarshal(message, &resp); err == nil && resp.RequestID != "" {
			// This is a tool response
			brtools.GlobalSessionManager.ResolveAction(resp.RequestID, resp.Result)
		} else {
			// Plain message, maybe chat or connection initialization
			msgStr := string(message)
			slog.Info("Received WS chat message", "msg", msgStr)
			
			go func(query string) {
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
