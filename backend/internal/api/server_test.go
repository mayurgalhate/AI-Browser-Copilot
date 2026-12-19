package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"browser-copilot-backend/internal/config"
	"browser-copilot-backend/internal/observability"
	brtools "browser-copilot-backend/internal/tools"
	"github.com/gin-gonic/gin"
)

func TestServer_ProtectedMetricsAndRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := &config.Config{
		AppEnv:       "production",
		APIAuthToken: "metrics-secret",
		RateLimitRPM: 60,
	}
	metrics := observability.NewMetrics()
	srv := NewServer(
		cfg,
		nil,
		nil,
		nil,
		brtools.NewSessionManager(nil, true),
		NewSessionOwnershipStore(),
		NewWSTicketStore(),
		NewSessionGuard(),
		NewRateLimiter(60, 15),
		metrics,
	)

	r := gin.New()
	srv.RegisterRoutes(r)

	// 1. Unauthenticated /metrics -> 401 + X-Request-ID header + 4xx metric recorded
	wUnauth := httptest.NewRecorder()
	reqUnauth := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.ServeHTTP(wUnauth, reqUnauth)
	if wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /metrics without token, got %d", wUnauth.Code)
	}
	if wUnauth.Header().Get("X-Request-ID") == "" {
		t.Fatal("expected X-Request-ID response header to be set")
	}

	// 2. Authenticated /metrics -> 200 with recorded 4xx count and echoed X-Request-ID
	wAuth := httptest.NewRecorder()
	reqAuth := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqAuth.Header.Set("Authorization", "Bearer metrics-secret")
	reqAuth.Header.Set("X-Request-ID", "trace_custom_1")
	r.ServeHTTP(wAuth, reqAuth)
	if wAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /metrics with token, got %d", wAuth.Code)
	}
	if wAuth.Header().Get("X-Request-ID") != "trace_custom_1" {
		t.Fatalf("expected echoed X-Request-ID, got %q", wAuth.Header().Get("X-Request-ID"))
	}

	var snap observability.MetricsSnapshot
	if err := json.Unmarshal(wAuth.Body.Bytes(), &snap); err != nil {
		t.Fatalf("failed to unmarshal metrics snapshot: %v", err)
	}
	if snap.APIErrors.REST4xx != 1 {
		t.Fatalf("expected 1 recorded 4xx error, got %d", snap.APIErrors.REST4xx)
	}
}
