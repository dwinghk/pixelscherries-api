package httpserver

import (
	"net/http"
	"strings"
)

// GuardUnsafeOrigins rejects state-changing requests that come from a browser
// origin outside the CORS allowlist. Cookie-authenticated endpoints rely on
// SameSite cookies as one layer and on this exact-origin check as another:
// CORS preflight does not protect simple cross-site POSTs.
//
// Requests without Origin or Sec-Fetch-Site are allowed so non-browser clients
// (curl, server-to-server calls) keep working. Browsers send at least one of
// those headers on cross-site unsafe requests.
func GuardUnsafeOrigins(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[origin] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}

			if origin := r.Header.Get("Origin"); origin != "" {
				if _, ok := allowed[origin]; !ok {
					WriteError(w, r, http.StatusForbidden, "forbidden", "Origin not allowed.")
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
				WriteError(w, r, http.StatusForbidden, "forbidden", "Origin not allowed.")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}
