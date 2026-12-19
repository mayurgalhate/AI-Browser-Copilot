package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"browser-copilot-backend/internal/config"
	"github.com/gin-gonic/gin"
)

func TestIsAllowedOrigin(t *testing.T) {
	allowed := []string{"chrome-extension://abcdef123", "http://localhost:*"}

	if !IsAllowedOrigin("chrome-extension://abcdef123", allowed) {
		t.Fatal("expected exact extension origin to be allowed")
	}
	if !IsAllowedOrigin("http://localhost:5173", allowed) {
		t.Fatal("expected wildcard localhost origin to be allowed")
	}
	if IsAllowedOrigin("https://evil.example.com", allowed) {
		t.Fatal("expected untrusted origin to be rejected")
	}
	if IsAllowedOrigin("", allowed) {
		t.Fatal("expected empty origin to be rejected")
	}
}

func TestAuthMiddleware_And_WSTicket(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 1. Production mode without API_AUTH_TOKEN rejects unauthenticated access
	prodCfg := &config.Config{AppEnv: "production", APIAuthToken: ""}
	rProd := gin.New()
	rProd.Use(AuthMiddleware(prodCfg))
	rProd.POST("/chat", ChatHandler)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/chat", bytes.NewBufferString(`{"message":"hi"}`))
	rProd.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when API_AUTH_TOKEN unset in production, got %d", w.Code)
	}

	// 2. Configured token requires Bearer/X-API-Key and issues single-use WS ticket
	authCfg := &config.Config{AppEnv: "production", APIAuthToken: "super-secret-token"}
	rAuth := gin.New()
	rAuth.Use(AuthMiddleware(authCfg))
	rAuth.POST("/auth/ws-ticket", WSTicketHandler)

	// Missing token -> 401
	wUnauth := httptest.NewRecorder()
	reqUnauth := httptest.NewRequest(http.MethodPost, "/auth/ws-ticket", bytes.NewBufferString(`{"session_id":"sess_1"}`))
	reqUnauth.Header.Set("Content-Type", "application/json")
	rAuth.ServeHTTP(wUnauth, reqUnauth)
	if wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", wUnauth.Code)
	}

	// Valid token -> 200 with single-use ticket; X-Client-ID header is ignored (identity derived from token)
	expectedClientID := deriveClientID("super-secret-token")
	wOK := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodPost, "/auth/ws-ticket", bytes.NewBufferString(`{"session_id":"sess_1"}`))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("Authorization", "Bearer super-secret-token")
	reqOK.Header.Set("X-Client-ID", "spoofed_client")
	rAuth.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 issuing ticket, got %d (%s)", wOK.Code, wOK.Body.String())
	}

	var body struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(wOK.Body.Bytes(), &body); err != nil || body.Ticket == "" {
		t.Fatalf("expected valid ticket in response, got %s", wOK.Body.String())
	}

	// Mismatched session cannot consume ticket
	if _, ok := GlobalWSTickets.Consume(body.Ticket, "sess_other"); ok {
		t.Fatal("expected ticket consume for wrong session_id to fail")
	}
	// Note: wrong-session attempt also invalidated single-use ticket; issue a fresh one and verify single-use
	t2, err := GlobalWSTickets.Issue(expectedClientID, "sess_1")
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}
	cid, ok := GlobalWSTickets.Consume(t2, "sess_1")
	if !ok || cid != expectedClientID {
		t.Fatalf("expected ticket consume to succeed for %q, got ok=%v cid=%q", expectedClientID, ok, cid)
	}
	if _, ok := GlobalWSTickets.Consume(t2, "sess_1"); ok {
		t.Fatal("expected second consume of same ticket to fail")
	}
}

func TestAuthenticateRequest_IgnoresSpoofedClientID(t *testing.T) {
	cfg := &config.Config{AppEnv: "production", APIAuthToken: "shared-secret"}
	r1 := httptest.NewRequest(http.MethodPost, "/chat", nil)
	r1.Header.Set("Authorization", "Bearer shared-secret")
	r1.Header.Set("X-Client-ID", "user_a")

	r2 := httptest.NewRequest(http.MethodPost, "/chat", nil)
	r2.Header.Set("Authorization", "Bearer shared-secret")
	r2.Header.Set("X-Client-ID", "user_b")

	cid1, s1, err1 := AuthenticateRequest(cfg, r1)
	cid2, s2, err2 := AuthenticateRequest(cfg, r2)
	if s1 != http.StatusOK || s2 != http.StatusOK || err1 != "" || err2 != "" {
		t.Fatalf("unexpected auth errors: (%d,%q) (%d,%q)", s1, err1, s2, err2)
	}
	if cid1 != cid2 || cid1 == "user_a" || cid1 == "user_b" {
		t.Fatalf("expected identical server-derived clientID ignoring X-Client-ID, got %q and %q", cid1, cid2)
	}

	devCfg := &config.Config{AppEnv: "development", APIAuthToken: ""}
	devReq := httptest.NewRequest(http.MethodPost, "/chat", nil)
	devReq.Header.Set("X-Client-ID", "spoofed_dev")
	devCID, _, _ := AuthenticateRequest(devCfg, devReq)
	if devCID != "dev-local" {
		t.Fatalf("expected 'dev-local' in unauthenticated dev mode, got %q", devCID)
	}
}

func TestSessionOwnershipStore(t *testing.T) {
	store := NewSessionOwnershipStore()
	if err := store.BindOrVerify("sess_owner_1", "client_a"); err != nil {
		t.Fatalf("expected first bind to succeed: %v", err)
	}
	if err := store.BindOrVerify("sess_owner_1", "client_a"); err != nil {
		t.Fatalf("expected same client to succeed: %v", err)
	}
	if err := store.BindOrVerify("sess_owner_1", "client_b"); err == nil {
		t.Fatal("expected different client to be rejected")
	}
	if err := store.BindOrVerify("../bad/session", "client_a"); err == nil {
		t.Fatal("expected invalid session_id to be rejected")
	}
}

func TestSessionGuard_ConcurrencyLimit(t *testing.T) {
	g := NewSessionGuard()
	if !g.TryAcquire("sess_1") {
		t.Fatal("expected first acquire to succeed")
	}
	if g.TryAcquire("sess_1") {
		t.Fatal("expected overlapping acquire for same session to fail")
	}
	if !g.TryAcquire("sess_2") {
		t.Fatal("expected acquire for different session to succeed")
	}
	g.Release("sess_1")
	if !g.TryAcquire("sess_1") {
		t.Fatal("expected acquire after release to succeed")
	}
	g.Release("sess_1")
	g.Release("sess_2")
	if g.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount 0 after releases, got %d", g.ActiveCount())
	}
}

func TestRateLimiter_AntiBypassAndCleanup(t *testing.T) {
	rl := NewRateLimiter(60, 2)
	rl.staleAfter = 10 * time.Millisecond

	// Keyed by clientID|IP, so changing session_id does not bypass
	r1 := httptest.NewRequest(http.MethodPost, "/chat", nil)
	r1.RemoteAddr = "10.0.0.1:1234"
	key := rateLimitKey("client_a", r1)

	if !rl.Allow(key) || !rl.Allow(key) {
		t.Fatal("expected initial burst of 2 to succeed")
	}
	if rl.Allow(key) {
		t.Fatal("expected 3rd request to be rate-limited")
	}

	// Verify stale bucket cleanup
	time.Sleep(20 * time.Millisecond)
	rl.lastCleanup = time.Now().Add(-2 * time.Minute)
	if !rl.Allow("client_b|10.0.0.2:1234") {
		t.Fatal("expected fresh client to succeed")
	}
	if rl.BucketCount() != 1 {
		t.Fatalf("expected stale bucket to be evicted leaving 1 bucket, got %d", rl.BucketCount())
	}
}

func TestReadyHandler_DegradedWhenUninitialized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/ready", ReadyHandler)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when DB/Redis uninitialized, got %d", w.Code)
	}
}
