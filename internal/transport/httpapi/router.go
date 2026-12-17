package httpapi

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"goim/internal/auth"
	"goim/internal/conversation"
)

func NewRouter(service *auth.Service, tokens auth.TokenVerifier, protected gin.HandlerFunc, conversations ...*conversation.Service) *gin.Engine {
	return NewRouterWithProtection(service, tokens, protected, NewProtection(&memoryAttempts{}, 16), conversations...)
}

func NewRouterWithProtection(service *auth.Service, tokens auth.TokenVerifier, protected gin.HandlerFunc, protection *Protection, conversations ...*conversation.Service) *gin.Engine {
	if protection == nil {
		protection = NewProtection(nil, 16)
	}
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	engine.RedirectTrailingSlash = false
	engine.UseRawPath = true
	engine.UnescapePathValues = true
	engine.NoRoute(serveMuxNotFound(engine))
	engine.NoMethod(serveMuxMethodNotAllowed)
	engine.Use(serveMuxPathNormalization)
	v1 := engine.Group("/v1")
	if service != nil {
		handler := &authHandler{service: service, protection: protection}
		v1.POST("/auth/register", protection.authSource("register"), handler.register)
		v1.POST("/auth/login", protection.authSource("login"), handler.login)
	}
	if protected != nil {
		v1.GET("/me", RequireUser(tokens), protected)
		v1.HEAD("/me", RequireUser(tokens), protected)
	}
	if len(conversations) > 0 && conversations[0] != nil {
		conversationHandler := &conversationHandler{service: conversations[0]}
		groupHandler := &groupHandler{service: conversations[0]}
		v1.GET("/conversations", RequireUser(tokens), conversationHandler.listConversations)
		v1.POST("/conversations/direct", RequireUser(tokens), conversationHandler.createDirect)
		v1.PUT("/conversations/:id/read", RequireUser(tokens), conversationHandler.markRead)
		v1.GET("/conversations/:id/read-state", RequireUser(tokens), conversationHandler.getReadState)
		v1.GET("/conversations/:id/messages", RequireUser(tokens), conversationHandler.listMessages)
		v1.HEAD("/conversations/:id/messages", RequireUser(tokens), conversationHandler.listMessages)
		v1.POST("/groups", RequireUser(tokens), protection.groupMutation, groupHandler.create)
		v1.POST("/groups/:id/members", RequireUser(tokens), protection.groupMutation, groupHandler.addMember)
		v1.GET("/group-invitations", RequireUser(tokens), groupHandler.listInvitations)
		v1.PUT("/group-invitations/:id", RequireUser(tokens), protection.groupMutation, groupHandler.respondInvitation)
	}
	return engine
}

func serveMuxPathNormalization(c *gin.Context) {
	if c.Request.Method == http.MethodConnect {
		return
	}
	escapedPath := c.Request.URL.EscapedPath()
	cleanedPath := cleanServeMuxPath(escapedPath)
	if cleanedPath == escapedPath {
		return
	}
	c.Redirect(http.StatusTemporaryRedirect, (&url.URL{
		Path:     cleanedPath,
		RawQuery: c.Request.URL.RawQuery,
	}).String())
	c.Abort()
}

func cleanServeMuxPath(requestPath string) string {
	if requestPath == "" {
		return "/"
	}
	if requestPath[0] != '/' {
		requestPath = "/" + requestPath
	}
	cleanedPath := path.Clean(requestPath)
	if requestPath[len(requestPath)-1] == '/' && cleanedPath != "/" {
		if len(requestPath) == len(cleanedPath)+1 && strings.HasPrefix(requestPath, cleanedPath) {
			return requestPath
		}
		return cleanedPath + "/"
	}
	return cleanedPath
}

func RequireUser(tokens auth.TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
			return
		}
		userID, err := tokens.Verify(strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
			return
		}
		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(auth.ContextWithUserID(c.Request.Context(), userID))
		c.Next()
	}
}

func serveMuxNotFound(engine *gin.Engine) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rawPath := normalizeServeMuxRawPath(c.Request.URL.RawPath); rawPath != c.Request.URL.RawPath {
			request := c.Request.Clone(c.Request.Context())
			requestURL := *c.Request.URL
			requestURL.RawPath = rawPath
			request.URL = &requestURL
			engine.ServeHTTP(c.Writer, request)
			c.Abort()
			return
		}
		http.NotFound(c.Writer, c.Request)
		c.Abort()
	}
}

func normalizeServeMuxRawPath(rawPath string) string {
	if rawPath == "" {
		return rawPath
	}
	var normalized strings.Builder
	normalized.Grow(len(rawPath))
	for index := 0; index < len(rawPath); index++ {
		if rawPath[index] != '%' || index+2 >= len(rawPath) {
			normalized.WriteByte(rawPath[index])
			continue
		}
		value, ok := unescapeUnreserved(rawPath[index+1], rawPath[index+2])
		if !ok {
			normalized.WriteByte(rawPath[index])
			continue
		}
		normalized.WriteByte(value)
		index += 2
	}
	return normalized.String()
}

func unescapeUnreserved(high, low byte) (byte, bool) {
	decode := func(value byte) (byte, bool) {
		switch {
		case '0' <= value && value <= '9':
			return value - '0', true
		case 'a' <= value && value <= 'f':
			return value - 'a' + 10, true
		case 'A' <= value && value <= 'F':
			return value - 'A' + 10, true
		default:
			return 0, false
		}
	}
	upper, upperOK := decode(high)
	lower, lowerOK := decode(low)
	if !upperOK || !lowerOK {
		return 0, false
	}
	value := upper<<4 | lower
	return value, ('a' <= value && value <= 'z') || ('A' <= value && value <= 'Z') || ('0' <= value && value <= '9') || value == '-' || value == '_' || value == '~'
}

func serveMuxMethodNotAllowed(c *gin.Context) {
	http.Error(c.Writer, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	c.Abort()
}
