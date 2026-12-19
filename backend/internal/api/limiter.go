package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// SessionGuard enforces at most one active agent execution per session_id.
type SessionGuard struct {
	mu     sync.Mutex
	active map[string]struct{}
}

func NewSessionGuard() *SessionGuard {
	return &SessionGuard{active: make(map[string]struct{})}
}

var GlobalSessionGuard = NewSessionGuard()

func (g *SessionGuard) TryAcquire(sessionID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, busy := g.active[sessionID]; busy {
		return false
	}
	g.active[sessionID] = struct{}{}
	return true
}

func (g *SessionGuard) Release(sessionID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.active, sessionID)
}

func (g *SessionGuard) ActiveCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.active)
}

type rateBucket struct {
	tokens   float64
	lastSeen time.Time
}

// RateLimiter implements a token-bucket rate limiter keyed by authenticated client identity + IP
// (never by caller-supplied session_id, preventing bypass via arbitrary session IDs).
type RateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*rateBucket
	ratePerSec  float64
	burst       float64
	staleAfter  time.Duration
	lastCleanup time.Time
}

func NewRateLimiter(rpm, burst int) *RateLimiter {
	if rpm <= 0 {
		rpm = 60
	}
	if burst <= 0 {
		burst = 15
	}
	return &RateLimiter{
		buckets:     make(map[string]*rateBucket),
		ratePerSec:  float64(rpm) / 60.0,
		burst:       float64(burst),
		staleAfter:  5 * time.Minute,
		lastCleanup: time.Now(),
	}
}

func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.Sub(rl.lastCleanup) >= time.Minute {
		for k, b := range rl.buckets {
			if now.Sub(b.lastSeen) > rl.staleAfter {
				delete(rl.buckets, k)
			}
		}
		rl.lastCleanup = now
	}

	b, exists := rl.buckets[key]
	if !exists {
		rl.buckets[key] = &rateBucket{tokens: rl.burst - 1, lastSeen: now}
		return true
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	b.tokens += elapsed * rl.ratePerSec
	if b.tokens > rl.burst {
		b.tokens = rl.burst
	}
	b.lastSeen = now

	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}

func (rl *RateLimiter) BucketCount() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.buckets)
}

func rateLimitKey(clientID string, r *http.Request) string {
	ip := r.RemoteAddr
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		ip = xff
	}
	return clientID + "|" + ip
}

// RateLimitMiddleware enforces rl on REST endpoints using authenticated client identity + IP.
func RateLimitMiddleware(rl *RateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := rateLimitKey(getClientID(c), c.Request)
		if !rl.Allow(key) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate limit exceeded"})
			return
		}
		c.Next()
	}
}
