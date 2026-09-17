package httpapi

import (
	"github.com/gin-gonic/gin"
)

type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(c *gin.Context, status int, code, message string) {
	c.Header("Content-Type", "application/json")
	c.AbortWithStatusJSON(status, errorResponse{Code: code, Message: message})
	_, _ = c.Writer.WriteString("\n")
}
