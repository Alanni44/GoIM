package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"goim/internal/auth"
)

const maxAuthBodyBytes = 16 * 1024

func decodeAuthRequest(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAuthBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	err := decoder.Decode(target)
	if err == nil {
		var extra any
		err = decoder.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(c, http.StatusRequestEntityTooLarge, "request_too_large", "request body exceeds 16 KiB")
	} else {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
	}
	return false
}

type authHandler struct {
	service    *auth.Service
	protection *Protection
}

func (h *authHandler) protectAccount(c *gin.Context, action, email string) bool {
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
	defer cancel()
	identity, err := h.service.AttemptIdentity(ctx, email)
	if err != nil {
		writeError(c, http.StatusServiceUnavailable, "unavailable", "authentication unavailable")
		return false
	}
	return h.protection.account(c, action, identity)
}

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

func (h *authHandler) register(c *gin.Context) {
	var request registerRequest
	if !decodeAuthRequest(c, &request) {
		return
	}
	if !h.protectAccount(c, "register", request.Email) {
		return
	}
	release, ok := h.protection.acquirePassword(c)
	if !ok {
		return
	}
	defer release()
	user, err := h.service.Register(c.Request.Context(), request.Email, request.Password, request.DisplayName)
	if errors.Is(err, auth.ErrEmailAlreadyRegistered) {
		writeError(c, http.StatusConflict, "email_already_registered", "email already registered")
		return
	}
	if err != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	writeJSON(c, http.StatusCreated, struct {
		User publicUser `json:"user"`
	}{User: newPublicUser(user)})
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *authHandler) login(c *gin.Context) {
	var request loginRequest
	if !decodeAuthRequest(c, &request) {
		return
	}
	if !h.protectAccount(c, "login", request.Email) {
		return
	}
	release, ok := h.protection.acquirePassword(c)
	if !ok {
		return
	}
	defer release()
	token, err := h.service.Login(c.Request.Context(), request.Email, request.Password)
	if err != nil {
		writeError(c, http.StatusUnauthorized, "invalid_credentials", "invalid email or password")
		return
	}
	writeJSON(c, http.StatusOK, struct {
		Token string `json:"token"`
	}{Token: token})
}

type publicUser struct {
	ID          uint64 `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

func newPublicUser(user auth.User) publicUser {
	return publicUser{ID: user.ID, Email: user.Email, DisplayName: user.DisplayName}
}

func writeJSON(c *gin.Context, status int, value any) {
	c.Header("Content-Type", "application/json")
	c.JSON(status, value)
	_, _ = c.Writer.WriteString("\n")
}
