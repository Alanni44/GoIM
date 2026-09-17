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
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	engine.RedirectTrailingSlash = false
	engine.UseRawPath = true
	engine.UnescapePathValues = true
	engine.NoRoute(serveMuxNotFound)
	engine.NoMethod(serveMuxMethodNotAllowed)
	engine.Use(serveMuxPathNormalization)
	v1 := engine.Group("/v1")
	if service != nil {
		handler := &authHandler{service: service}
		v1.POST("/auth/register", handler.register)
		v1.POST("/auth/login", handler.login)
	}
	if protected != nil {
		v1.GET("/me", RequireUser(tokens), protected)
		v1.HEAD("/me", RequireUser(tokens), protected)
	}
	if len(conversations) > 0 && conversations[0] != nil {
		conversationHandler := &conversationHandler{service: conversations[0]}
		groupHandler := &groupHandler{service: conversations[0]}
		v1.POST("/conversations/direct", RequireUser(tokens), conversationHandler.createDirect)
		v1.GET("/conversations/:id/messages", RequireUser(tokens), conversationHandler.listMessages)
		v1.HEAD("/conversations/:id/messages", RequireUser(tokens), conversationHandler.listMessages)
		v1.POST("/groups", RequireUser(tokens), groupHandler.create)
		v1.POST("/groups/:id/members", RequireUser(tokens), groupHandler.addMember)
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

func serveMuxNotFound(c *gin.Context) {
	http.NotFound(c.Writer, c.Request)
	c.Abort()
}

func serveMuxMethodNotAllowed(c *gin.Context) {
	http.Error(c.Writer, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	c.Abort()
}
