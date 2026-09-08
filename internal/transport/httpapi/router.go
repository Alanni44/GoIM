package httpapi

import (
	"net/http"
	"strings"

	"goim/internal/auth"
	"goim/internal/conversation"
)

func NewRouter(service *auth.Service, tokens auth.TokenVerifier, protected http.Handler, conversations ...*conversation.Service) http.Handler {
	mux := http.NewServeMux()
	if service != nil {
		handler := &authHandler{service: service}
		mux.HandleFunc("POST /v1/auth/register", handler.register)
		mux.HandleFunc("POST /v1/auth/login", handler.login)
	}
	if protected != nil {
		mux.Handle("GET /v1/me", RequireUser(tokens, protected))
	}
	if len(conversations) > 0 && conversations[0] != nil {
		conversationHandler := &conversationHandler{service: conversations[0]}
		groupHandler := &groupHandler{service: conversations[0]}
		mux.Handle("POST /v1/conversations/direct", RequireUser(tokens, http.HandlerFunc(conversationHandler.createDirect)))
		mux.Handle("GET /v1/conversations/{id}/messages", RequireUser(tokens, http.HandlerFunc(conversationHandler.listMessages)))
		mux.Handle("POST /v1/groups", RequireUser(tokens, http.HandlerFunc(groupHandler.create)))
		mux.Handle("POST /v1/groups/{id}/members", RequireUser(tokens, http.HandlerFunc(groupHandler.addMember)))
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
