package httpserver

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	rateLimiterMaxEntries = 1024
	rateLimiterIdleTTL    = 10 * time.Minute
)

type rateLimiterEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// IPRateLimiter keeps one token bucket per client IP. It is in-process and
// assumes a single API instance, matching the v1 architecture.
type IPRateLimiter struct {
	mu         sync.Mutex
	limit      rate.Limit
	burst      int
	maxEntries int
	entries    map[string]*rateLimiterEntry
}

func NewIPRateLimiter(perMinute float64, burst int) *IPRateLimiter {
	if perMinute <= 0 {
		perMinute = 1
	}
	if burst < 1 {
		burst = 1
	}
	return &IPRateLimiter{
		limit:      rate.Limit(perMinute / 60),
		burst:      burst,
		maxEntries: rateLimiterMaxEntries,
		entries:    make(map[string]*rateLimiterEntry),
	}
}

// Allow reports whether ip may make a request now. When denied, retryAfter is
// a conservative hint (at least one second) until a token is available again.
func (l *IPRateLimiter) Allow(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	entry, ok := l.entries[ip]
	if !ok {
		if len(l.entries) >= l.maxEntries {
			l.pruneLocked(now)
			if len(l.entries) >= l.maxEntries {
				l.evictOldestLocked()
			}
		}
		entry = &rateLimiterEntry{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.entries[ip] = entry
	}
	entry.lastSeen = now

	if entry.limiter.Allow() {
		return true, 0
	}
	seconds := math.Ceil(1 / float64(l.limit))
	if seconds < 1 {
		seconds = 1
	}
	return false, time.Duration(seconds) * time.Second
}

func (l *IPRateLimiter) pruneLocked(now time.Time) {
	for ip, entry := range l.entries {
		if now.Sub(entry.lastSeen) > rateLimiterIdleTTL {
			delete(l.entries, ip)
		}
	}
}

// evictOldestLocked removes the least recently seen entry so the map stays
// bounded even under an IP-diverse flood where nothing is idle yet.
func (l *IPRateLimiter) evictOldestLocked() {
	var oldestIP string
	var oldestSeen time.Time
	found := false
	for ip, entry := range l.entries {
		if !found || entry.lastSeen.Before(oldestSeen) {
			oldestIP = ip
			oldestSeen = entry.lastSeen
			found = true
		}
	}
	if found {
		delete(l.entries, oldestIP)
	}
}

// Middleware rate-limits by the request's RemoteAddr host. Forwarded headers
// are deliberately not trusted in this slice.
func (l *IPRateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := l.Allow(clientIP(r.RemoteAddr))
		if !allowed {
			seconds := int(math.Ceil(retryAfter.Seconds()))
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			WriteError(w, r, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		if remoteAddr == "" {
			return "unknown"
		}
		return remoteAddr
	}
	return host
}
