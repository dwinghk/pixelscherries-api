package httpserver

import (
	"log/slog"
	"net/http"
	"time"

	"bookingsys/internal/platform/authn"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(payload []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	written, err := r.ResponseWriter.Write(payload)
	r.bytes += written
	return written, err
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// RequestLogger emits one structured log line per request with method, path,
// status, bytes, duration, request id and (when present) user id. It never logs
// headers or bodies.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			started := time.Now()
			recorder := &statusRecorder{ResponseWriter: w}

			// Inner middleware (RequireAuth) fills this sink after validating the
			// token, so the log line can attribute the request to the user even
			// though the outer request context is immutable.
			sink := &authn.PrincipalSink{}
			request := r.WithContext(authn.WithPrincipalSink(r.Context(), sink))

			next.ServeHTTP(recorder, request)

			status := recorder.status
			if status == 0 {
				status = http.StatusOK
			}
			attributes := []any{
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", recorder.bytes,
				"duration", time.Since(started),
				"request_id", RequestIDFromContext(request.Context()),
			}
			principal, ok := sink.Get()
			if !ok {
				principal, ok = authn.PrincipalFromContext(request.Context())
			}
			if ok {
				attributes = append(attributes, "user_id", principal.UserID.String())
			}
			if logger != nil {
				logger.Info("http request", attributes...)
			}
		})
	}
}
