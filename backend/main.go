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

	"browser-copilot-backend/internal/agent"
	"browser-copilot-backend/internal/api"
	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/db"
	"browser-copilot-backend/internal/observability"
	brtools "browser-copilot-backend/internal/tools"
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

	// Wire dependencies via Composition Root
	metrics := observability.NewMetrics()
	toolsMgr := brtools.NewSessionManager(db.PG, true)
	agentSvc := agent.NewService(config.AppConfig, db.PG, db.RDB, toolsMgr, metrics)
	srvHandler := api.NewServer(
		config.AppConfig,
		agentSvc,
		db.PG,
		db.RDB,
		toolsMgr,
		api.NewSessionOwnershipStore(),
		api.NewWSTicketStore(),
		api.NewSessionGuard(),
		api.NewRateLimiter(config.AppConfig.RateLimitRPM, 15),
		metrics,
	)

	// Setup Gin Router
	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()
	srvHandler.RegisterRoutes(r)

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
