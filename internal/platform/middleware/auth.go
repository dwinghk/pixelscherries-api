package middleware

import (
	"net/http"
	"strings"

	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/httpserver"
)

type TokenParser interface {
	Parse(token string) (authn.AccessClaims, error)
}

func bearerToken(header string) (string, bool) {
	fields := strings.Fields(header)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return "", false
	}
	return fields[1], true
}

// RequireAuth validates a Bearer access token and stores the principal in the
// request context. All failure modes return the same 401 response.
func RequireAuth(parser TokenParser) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok || parser == nil {
				httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
				return
			}
			claims, err := parser.Parse(token)
			if err != nil {
				httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
				return
			}
			principal := authn.Principal{
				UserID:     claims.UserID,
				Role:       claims.Role,
				BusinessID: claims.BusinessID,
			}
			ctx := authn.WithPrincipal(r.Context(), principal)
			if sink, ok := authn.PrincipalSinkFromContext(ctx); ok {
				sink.Set(principal)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireRole allows only the listed roles. It must run after RequireAuth.
func RequireRole(roles ...authn.Role) func(http.Handler) http.Handler {
	allowed := make(map[authn.Role]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := authn.PrincipalFromContext(r.Context())
			if !ok {
				httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
				return
			}
			if _, ok := allowed[principal.Role]; !ok {
				httpserver.WriteError(w, r, http.StatusForbidden, "forbidden", "You do not have permission to access this resource.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireTenant allows only principals whose token carries a business id.
func RequireTenant(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := authn.PrincipalFromContext(r.Context())
		if !ok {
			httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
			return
		}
		if principal.BusinessID == nil {
			httpserver.WriteError(w, r, http.StatusForbidden, "forbidden", "You do not have permission to access this resource.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
