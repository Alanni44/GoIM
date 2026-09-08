package httpapi

import (
	"net/http"
	"strings"

	"goim/internal/auth"
)

func NewRouter(service *auth.Service, tokens auth.TokenVerifier, protected http.Handler) http.Handler {
	mux := http.NewServeMux()
	handler := &authHandler{service: service}
	mux.HandleFunc("POST /v1/auth/register", handler.register)
	mux.HandleFunc("POST /v1/auth/login", handler.login)
	if protected != nil {
		mux.Handle("GET /v1/me", RequireUser(tokens, protected))
	}
	return mux
}

func RequireUser(tokens auth.TokenVerifier, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
			return
		}
		userID, err := tokens.Verify(strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.ContextWithUserID(r.Context(), userID)))
	})
}
