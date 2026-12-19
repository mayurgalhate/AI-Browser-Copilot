package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"browser-copilot-backend/internal/api"
	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/db"
)

func main() {
	// Setup structured logging
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Load centralized configuration
	config.LoadConfig()

	// Initialize Data Layers
	db.InitPostgres()
	db.InitRedis()

	// Configure Rate Limiter
	api.GlobalRateLimiter = api.NewRateLimiter(config.AppConfig.RateLimitRPM, 15)

	// Setup Gin Router
	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()

	// Liveness & Readiness Probes
	r.GET("/health", api.HealthHandler)
	r.GET("/ready", api.ReadyHandler)

	// WebSocket (validates origin, WS ticket or dev mode, and session ownership)
	r.GET("/ws", api.WsHandler)

	// Authenticated & Rate-Limited REST Endpoints
	protected := r.Group("/")
	protected.Use(api.AuthMiddleware(config.AppConfig), api.RateLimitMiddleware(api.GlobalRateLimiter))
	{
		protected.POST("/auth/ws-ticket", api.WSTicketHandler)
		protected.POST("/chat", api.ChatHandler)
		protected.POST("/remember", api.RememberHandler)
		protected.POST("/remember/batch", api.RememberBatchHandler)
		protected.DELETE("/history/:session_id", api.HistoryClearHandler)
	}

	srv := &http.Server{
		Addr:    ":8080",
		Handler: r,
	}

	// Start Server
	go func() {
		slog.Info("Server starting on port 8080...")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("ListenAndServe Error", "error", err)
		}
	}()

	// Graceful Shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	slog.Info("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("Server forced to shutdown", "error", err)
	}

	slog.Info("Server exiting")
}
