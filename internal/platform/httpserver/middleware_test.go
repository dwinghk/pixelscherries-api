package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestCORS(t *testing.T) {
	const allowedOrigin = "http://localhost:5173"
	handlerCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	middleware := CORS([]string{allowedOrigin})(next)

	t.Run("allowed preflight", func(t *testing.T) {
		handlerCalled = false
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
		request.Header.Set("Origin", allowedOrigin)
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)

		middleware.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", recorder.Code)
		}
		if handlerCalled {
			t.Fatal("preflight reached the next handler")
		}
		if recorder.Header().Get("Access-Control-Allow-Origin") != allowedOrigin {
			t.Errorf("ACAO = %q", recorder.Header().Get("Access-Control-Allow-Origin"))
		}
		if recorder.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Error("credentials are not allowed")
		}
		if recorder.Header().Get("Access-Control-Allow-Methods") == "" {
			t.Error("missing Allow-Methods")
		}
		if recorder.Header().Get("Access-Control-Allow-Headers") == "" {
			t.Error("missing Allow-Headers")
		}
		if recorder.Header().Get("Access-Control-Max-Age") != "300" {
			t.Errorf("Max-Age = %q", recorder.Header().Get("Access-Control-Max-Age"))
		}
	})

	t.Run("disallowed preflight", func(t *testing.T) {
		handlerCalled = false
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
		request.Header.Set("Origin", "https://evil.test")
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)

		middleware.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", recorder.Code)
		}
		if handlerCalled {
			t.Fatal("disallowed preflight reached the next handler")
		}
		if recorder.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Error("disallowed origin received ACAO")
		}
		envelope := decodeError(t, recorder)
		if envelope.Error.Code != "forbidden" {
			t.Errorf("code = %q, want forbidden", envelope.Error.Code)
		}
	})

	t.Run("allowed simple request", func(t *testing.T) {
		handlerCalled = false
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		request.Header.Set("Origin", allowedOrigin)

		middleware.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK || !handlerCalled {
			t.Fatalf("status = %d, handlerCalled = %v", recorder.Code, handlerCalled)
		}
		if recorder.Header().Get("Access-Control-Allow-Origin") != allowedOrigin {
			t.Errorf("ACAO = %q", recorder.Header().Get("Access-Control-Allow-Origin"))
		}
		if recorder.Header().Get("Vary") == "" {
			t.Error("missing Vary header")
		}
	})

	t.Run("disallowed simple request passes through without CORS headers", func(t *testing.T) {
		handlerCalled = false
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		request.Header.Set("Origin", "https://evil.test")

		middleware.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK || !handlerCalled {
			t.Fatalf("status = %d, handlerCalled = %v", recorder.Code, handlerCalled)
		}
		if recorder.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Error("disallowed origin received ACAO")
		}
	})

	t.Run("request without Origin is unaffected", func(t *testing.T) {
		handlerCalled = false
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/healthz", nil)

		middleware.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK || !handlerCalled {
			t.Fatalf("status = %d, handlerCalled = %v", recorder.Code, handlerCalled)
		}
		if recorder.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Error("request without Origin received ACAO")
		}
	})
}

func TestIPRateLimiterAllow(t *testing.T) {
	limiter := NewIPRateLimiter(60, 2)

	for i := 0; i < 2; i++ {
		allowed, _ := limiter.Allow("1.2.3.4")
		if !allowed {
			t.Fatalf("request %d for 1.2.3.4 was denied within burst", i+1)
		}
	}
	allowed, retryAfter := limiter.Allow("1.2.3.4")
	if allowed {
		t.Fatal("third request for 1.2.3.4 was allowed beyond burst 2")
	}
	if retryAfter <= 0 {
		t.Fatalf("retryAfter = %v, want positive", retryAfter)
	}
	if allowed, _ := limiter.Allow("5.6.7.8"); !allowed {
		t.Fatal("a different IP was denied")
	}
}

func TestIPRateLimiterMiddleware(t *testing.T) {
	limiter := NewIPRateLimiter(60, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := limiter.Middleware(next)

	first := httptest.NewRecorder()
	firstRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	firstRequest.RemoteAddr = "1.2.3.4:1111"
	handler.ServeHTTP(first, firstRequest)
	if first.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want 200", first.Code)
	}

	second := httptest.NewRecorder()
	secondRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	secondRequest.RemoteAddr = "1.2.3.4:2222"
	secondRequest.Header.Set("X-Forwarded-For", "9.9.9.9")
	handler.ServeHTTP(second, secondRequest)
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second request status = %d, want 429", second.Code)
	}
	retryAfter, err := strconv.Atoi(second.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After = %q, want an integer >= 1", second.Header().Get("Retry-After"))
	}
	var envelope ErrorEnvelope
	if err := json.Unmarshal(second.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	if envelope.Error.Code != "rate_limited" {
		t.Errorf("code = %q, want rate_limited", envelope.Error.Code)
	}

	third := httptest.NewRecorder()
	thirdRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	thirdRequest.RemoteAddr = "5.6.7.8:1111"
	handler.ServeHTTP(third, thirdRequest)
	if third.Code != http.StatusOK {
		t.Fatalf("different IP status = %d, want 200", third.Code)
	}
}

func TestIPRateLimiterBoundsEntries(t *testing.T) {
	limiter := NewIPRateLimiter(60, 1)
	limiter.maxEntries = 3

	for _, ip := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"} {
		if allowed, _ := limiter.Allow(ip); !allowed {
			t.Fatalf("IP %s was denied within the cap", ip)
		}
	}
	if allowed, _ := limiter.Allow("10.0.0.4"); !allowed {
		t.Fatal("a new IP was denied when at the cap instead of evicting an old entry")
	}

	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	if len(limiter.entries) != 3 {
		t.Fatalf("entries = %d, want 3 (hard cap)", len(limiter.entries))
	}
	if _, ok := limiter.entries["10.0.0.1"]; ok {
		t.Error("oldest entry 10.0.0.1 was not evicted")
	}
	if _, ok := limiter.entries["10.0.0.4"]; !ok {
		t.Error("new entry 10.0.0.4 was not stored")
	}
}
