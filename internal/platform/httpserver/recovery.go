package httpserver

import (
	"log/slog"
	"net/http"
	"runtime/debug"
)

// Recovery converts a panic into the standard 500 error envelope and logs the
// panic value with its stack server-side.
func Recovery(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recovered := recover(); recovered != nil {
					if logger != nil {
						logger.Error(
							"panic recovered",
							"panic", recovered,
							"stack", string(debug.Stack()),
							"request_id", RequestIDFromContext(r.Context()),
						)
					}
					WriteError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error.")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
