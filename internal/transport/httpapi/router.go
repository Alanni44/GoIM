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
	engine.Use(serveMuxPathNormalization)
	v1 := engine.Group("/v1")
	if service != nil {
		handler := &authHandler{service: service}
		v1.POST("/auth/register", gin.WrapF(handler.register))
		v1.POST("/auth/login", gin.WrapF(handler.login))
	}
	if protected != nil {
		v1.GET("/me", RequireUser(tokens), protected)
		v1.HEAD("/me", RequireUser(tokens), protected)
	}
	if len(conversations) > 0 && conversations[0] != nil {
		conversationHandler := &conversationHandler{service: conversations[0]}
		groupHandler := &groupHandler{service: conversations[0]}
		v1.POST("/conversations/direct", RequireUser(tokens), gin.WrapF(conversationHandler.createDirect))
		v1.GET("/conversations/:id/messages", RequireUser(tokens), legacyPathValues, gin.WrapF(conversationHandler.listMessages))
		v1.HEAD("/conversations/:id/messages", RequireUser(tokens), legacyPathValues, gin.WrapF(conversationHandler.listMessages))
		v1.POST("/groups", RequireUser(tokens), gin.WrapF(groupHandler.create))
		v1.POST("/groups/:id/members", RequireUser(tokens), legacyPathValues, gin.WrapF(groupHandler.addMember))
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

func legacyPathValues(c *gin.Context) {
	for _, param := range c.Params {
		c.Request.SetPathValue(param.Key, param.Value)
	}
}

func RequireUser(tokens auth.TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(c.Writer, http.StatusUnauthorized, "unauthenticated", "authentication required")
			c.Abort()
			return
		}
		userID, err := tokens.Verify(strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			writeError(c.Writer, http.StatusUnauthorized, "unauthenticated", "authentication required")
			c.Abort()
			return
		}
		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(auth.ContextWithUserID(c.Request.Context(), userID))
		c.Next()
	}
}
