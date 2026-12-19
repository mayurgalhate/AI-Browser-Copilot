package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"browser-copilot-backend/internal/config"
	"github.com/gin-gonic/gin"
)

const (
	ctxClientIDKey = "client_id"
	wsTicketTTL    = 30 * time.Second
)

var (
	validSessionIDRe  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	ErrInvalidSession = errors.New("invalid session_id format")
	ErrSessionOwner   = errors.New("session belongs to another client")
)

// IsAllowedOrigin validates WebSocket Origin headers against explicitly configured trusted origins.
func IsAllowedOrigin(origin string, allowed []string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return false
	}
	for _, pattern := range allowed {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if strings.HasSuffix(pattern, "*") {
			prefix := strings.TrimSuffix(pattern, "*")
			if strings.HasPrefix(origin, prefix) {
				return true
			}
			continue
		}
		if origin == pattern {
			return true
		}
	}
	return false
}

// ValidateSessionID ensures session_id is safe and bounded.
func ValidateSessionID(sessionID string) error {
	if !validSessionIDRe.MatchString(sessionID) {
		return ErrInvalidSession
	}
	return nil
}

// SessionOwnershipStore binds each session_id to its first authenticated client_id.
type SessionOwnershipStore struct {
	mu     sync.RWMutex
	owners map[string]string
}

func NewSessionOwnershipStore() *SessionOwnershipStore {
	return &SessionOwnershipStore{owners: make(map[string]string)}
}

var GlobalSessionOwners = NewSessionOwnershipStore()

func (s *SessionOwnershipStore) BindOrVerify(sessionID, clientID string) error {
	if err := ValidateSessionID(sessionID); err != nil {
		return err
	}
	if clientID == "" {
		return ErrSessionOwner
	}

	s.mu.RLock()
	owner, exists := s.owners[sessionID]
	s.mu.RUnlock()
	if exists {
		if owner != clientID {
			return ErrSessionOwner
		}
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if owner, exists := s.owners[sessionID]; exists {
		if owner != clientID {
			return ErrSessionOwner
		}
		return nil
	}
	s.owners[sessionID] = clientID
	return nil
}

type wsTicket struct {
	clientID  string
	sessionID string
	expiresAt time.Time
}

// WSTicketStore issues short-lived, single-use WebSocket authentication tickets.
type WSTicketStore struct {
	mu      sync.Mutex
	tickets map[string]wsTicket
}

func NewWSTicketStore() *WSTicketStore {
	return &WSTicketStore{tickets: make(map[string]wsTicket)}
}

var GlobalWSTickets = NewWSTicketStore()

func (s *WSTicketStore) Issue(clientID, sessionID string) (string, error) {
	if err := ValidateSessionID(sessionID); err != nil {
		return "", err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.tickets {
		if now.After(v.expiresAt) {
			delete(s.tickets, k)
		}
	}
	s.tickets[token] = wsTicket{
		clientID:  clientID,
		sessionID: sessionID,
		expiresAt: now.Add(wsTicketTTL),
	}
	return token, nil
}

func (s *WSTicketStore) Consume(ticket, sessionID string) (string, bool) {
	if ticket == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.tickets[ticket]
	if !ok {
		return "", false
	}
	delete(s.tickets, ticket) // single-use
	if time.Now().After(entry.expiresAt) || entry.sessionID != sessionID {
		return "", false
	}
	return entry.clientID, true
}

func extractBearerOrAPIKey(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}

func deriveClientID(r *http.Request, token string) string {
	if cid := strings.TrimSpace(r.Header.Get("X-Client-ID")); cid != "" && validSessionIDRe.MatchString(cid) {
		return cid
	}
	sum := sha256.Sum256([]byte(token))
	return "client_" + hex.EncodeToString(sum[:6])
}

// AuthenticateRequest validates API_AUTH_TOKEN (only allowing unauthenticated access in explicit development mode).
func AuthenticateRequest(cfg *config.Config, r *http.Request) (string, int, string) {
	if cfg == nil || cfg.APIAuthToken == "" {
		if cfg != nil && cfg.AppEnv == "development" {
			if cid := strings.TrimSpace(r.Header.Get("X-Client-ID")); cid != "" && validSessionIDRe.MatchString(cid) {
				return cid, http.StatusOK, ""
			}
			return "dev-local", http.StatusOK, ""
		}
		return "", http.StatusUnauthorized, "API_AUTH_TOKEN must be configured outside development mode"
	}

	provided := extractBearerOrAPIKey(r)
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(cfg.APIAuthToken)) != 1 {
		return "", http.StatusUnauthorized, "invalid or missing API token"
	}
	return deriveClientID(r, provided), http.StatusOK, ""
}

// AuthMiddleware enforces authentication on REST endpoints.
func AuthMiddleware(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		clientID, status, errMsg := AuthenticateRequest(cfg, c.Request)
		if errMsg != "" {
			c.AbortWithStatusJSON(status, gin.H{"error": errMsg})
			return
		}
		c.Set(ctxClientIDKey, clientID)
		c.Next()
	}
}

func getClientID(c *gin.Context) string {
	if v, ok := c.Get(ctxClientIDKey); ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return "dev-local"
}
