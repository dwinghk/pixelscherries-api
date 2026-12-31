package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
)

func newBufferLogger() (*slog.Logger, *bytes.Buffer) {
	buffer := &bytes.Buffer{}
	return slog.New(slog.NewJSONHandler(buffer, nil)), buffer
}

func decodeError(t *testing.T, recorder *httptest.ResponseRecorder) ErrorEnvelope {
	t.Helper()
	var envelope ErrorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope %q: %v", recorder.Body.String(), err)
	}
	return envelope
}

func TestWriteData(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteData(recorder, http.StatusCreated, map[string]string{"hello": "world"})

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	var body struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Data["hello"] != "world" {
		t.Fatalf("data = %#v", body.Data)
	}
}

func TestWriteJSON(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteJSON(recorder, http.StatusOK, map[string]any{"status": "ok"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body = %#v", body)
	}
}

func TestWriteError(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/x", nil)
	request = request.WithContext(WithRequestID(request.Context(), "req-1"))

	WriteError(recorder, request, http.StatusUnauthorized, "unauthorized", "Authentication required.")

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	envelope := decodeError(t, recorder)
	if envelope.Error.Code != "unauthorized" || envelope.Error.Message != "Authentication required." || envelope.Error.RequestID != "req-1" {
		t.Fatalf("envelope = %+v", envelope.Error)
	}
}

func TestRequestID(t *testing.T) {
	var seenInContext string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenInContext = RequestIDFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	t.Run("generates a UUID when absent", func(t *testing.T) {
		seenInContext = ""
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		RequestID(handler).ServeHTTP(recorder, request)

		id := recorder.Header().Get("X-Request-ID")
		if _, err := uuid.Parse(id); err != nil {
			t.Fatalf("generated request id %q is not a UUID: %v", id, err)
		}
		if seenInContext != id {
			t.Fatalf("context id = %q, response header = %q", seenInContext, id)
		}
	})

	t.Run("keeps a valid inbound id", func(t *testing.T) {
		seenInContext = ""
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set("X-Request-ID", "abc-123")
		RequestID(handler).ServeHTTP(recorder, request)
		if got := recorder.Header().Get("X-Request-ID"); got != "abc-123" {
			t.Fatalf("header = %q, want abc-123", got)
		}
		if seenInContext != "abc-123" {
			t.Fatalf("context id = %q, want abc-123", seenInContext)
		}
	})

	t.Run("replaces invalid inbound ids", func(t *testing.T) {
		for _, inbound := range []string{
			"contains spaces",
			strings.Repeat("a", 129),
			"bad!character",
		} {
			seenInContext = ""
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.Header.Set("X-Request-ID", inbound)
			RequestID(handler).ServeHTTP(recorder, request)
			got := recorder.Header().Get("X-Request-ID")
			if got == inbound {
				t.Errorf("invalid inbound id %q was kept", inbound)
			}
			if _, err := uuid.Parse(got); err != nil {
				t.Errorf("replacement id %q is not a UUID: %v", got, err)
			}
		}
	})
}

func TestRecovery(t *testing.T) {
	logger, buffer := newBufferLogger()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom-panic-value")
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/panic", nil)

	RequestID(Recovery(logger)(handler)).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
	envelope := decodeError(t, recorder)
	if envelope.Error.Code != "internal_error" || envelope.Error.Message != "Internal server error." {
		t.Fatalf("envelope = %+v", envelope.Error)
	}
	if envelope.Error.RequestID == "" || envelope.Error.RequestID != recorder.Header().Get("X-Request-ID") {
		t.Fatalf("request id mismatch: body=%q header=%q", envelope.Error.RequestID, recorder.Header().Get("X-Request-ID"))
	}
	if strings.Contains(recorder.Body.String(), "boom-panic-value") {
		t.Fatal("panic value leaked into the response")
	}
	logged := buffer.String()
	if !strings.Contains(logged, "boom-panic-value") || !strings.Contains(logged, "panic recovered") {
		t.Fatalf("log does not contain the recovered panic: %s", logged)
	}
	if !strings.Contains(logged, envelope.Error.RequestID) {
		t.Fatalf("log does not contain the request id: %s", logged)
	}
}

func TestRequestLogger(t *testing.T) {
	logger, buffer := newBufferLogger()
	const bodyText = "sensitive-body-text"
	const token = "super-secret-token"

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := authn.PrincipalFromContext(r.Context()); !ok || p.UserID == uuid.Nil {
			t.Error("handler did not see the principal in context")
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(bodyText))
	})

	userID := uuid.New()
	request := httptest.NewRequest(http.MethodPost, "/logged/path?q=1", strings.NewReader("request-body-secret"))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-Request-ID", "req-log-1")
	request = request.WithContext(authn.WithPrincipal(request.Context(), authn.Principal{UserID: userID, Role: authn.RoleStaff}))

	recorder := httptest.NewRecorder()
	RequestID(RequestLogger(logger)(handler)).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", recorder.Code)
	}
	logged := buffer.String()
	if strings.Contains(logged, token) || strings.Contains(logged, bodyText) || strings.Contains(logged, "request-body-secret") {
		t.Fatalf("log leaked headers or body: %s", logged)
	}

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(logged)), &entry); err != nil {
		t.Fatalf("decode log line %q: %v", logged, err)
	}
	if entry["method"] != http.MethodPost || entry["path"] != "/logged/path" {
		t.Errorf("method/path = %v/%v", entry["method"], entry["path"])
	}
	if entry["status"] != float64(http.StatusCreated) {
		t.Errorf("status = %v, want 201", entry["status"])
	}
	if entry["bytes"] != float64(len(bodyText)) {
		t.Errorf("bytes = %v, want %d", entry["bytes"], len(bodyText))
	}
	if entry["request_id"] != "req-log-1" {
		t.Errorf("request_id = %v", entry["request_id"])
	}
	if entry["user_id"] != userID.String() {
		t.Errorf("user_id = %v, want %v", entry["user_id"], userID)
	}
	if _, ok := entry["duration"]; !ok {
		t.Error("log entry has no duration field")
	}
}

func TestRequestIDFromContextEmpty(t *testing.T) {
	if got := RequestIDFromContext(context.Background()); got != "" {
		t.Fatalf("RequestIDFromContext(empty) = %q, want empty", got)
	}
}
