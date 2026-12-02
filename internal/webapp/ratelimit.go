package webapp

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	rateLimiterIdleTTL   = 10 * time.Minute
	rateLimiterMaxKeys   = 1024
)

type rateBucket struct {
	tokens   float64
	lastSeen time.Time
}

// rateLimiter enforces a lightweight per-key token bucket in memory so abusive
// bursts against public callbacks and verification routes fail fast without an
// external dependency.
type rateLimiter struct {
	ratePerSec float64
	burst      float64

	mu      sync.Mutex
	buckets map[string]*rateBucket
}

func newRateLimiter(ratePerMin float64, burst int) *rateLimiter {
	return &rateLimiter{
		ratePerSec: ratePerMin / 60.0,
		burst:      float64(burst),
		buckets:    make(map[string]*rateBucket),
	}
}

func (l *rateLimiter) allow(key string, now time.Time) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) > rateLimiterMaxKeys {
		for k, b := range l.buckets {
			if now.Sub(b.lastSeen) > rateLimiterIdleTTL {
				delete(l.buckets, k)
			}
		}
	}

	b, ok := l.buckets[key]
	if !ok {
		l.buckets[key] = &rateBucket{tokens: l.burst - 1, lastSeen: now}
		return l.burst >= 1
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.ratePerSec
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.lastSeen = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	if addr := strings.TrimSpace(r.RemoteAddr); addr != "" {
		return addr
	}
	return "unknown"
}
