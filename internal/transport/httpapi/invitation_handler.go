package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"goim/internal/auth"
	"goim/internal/conversation"
)

const maxGroupBodyBytes = 32 * 1024

func decodeGroupRequest(c *gin.Context, target any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxGroupBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(c, http.StatusRequestEntityTooLarge, "request_too_large", "request body exceeds 32 KiB")
		return false
	}
	if err != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return false
	}
	var extra any
	if !errors.Is(decoder.Decode(&extra), io.EOF) {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return false
	}
	return true
}

func (h *groupHandler) listInvitations(c *gin.Context) {
	user, _ := auth.UserIDFromContext(c.Request.Context())
	after, ok := queryUint64(c, "after_id", 0)
	if !ok {
		writeError(c, 400, "invalid_request", "invalid cursor")
		return
	}
	limit, ok := queryLimit(c)
	if !ok {
		writeError(c, 400, "invalid_request", "invalid limit")
		return
	}
	invitations, err := h.service.ListInvitations(c.Request.Context(), user, after, limit)
	if err != nil {
		writeError(c, 500, "internal_error", "internal server error")
		return
	}
	writeJSON(c, 200, struct {
		Invitations []conversation.Invitation `json:"invitations"`
	}{invitations})
}

func (h *groupHandler) respondInvitation(c *gin.Context) {
	user, _ := auth.UserIDFromContext(c.Request.Context())
	id, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, 400, "invalid_request", "invalid invitation")
		return
	}
	var request struct {
		Accept *bool `json:"accept"`
	}
	if !decodeGroupRequest(c, &request) {
		return
	}
	if request.Accept == nil {
		writeError(c, 400, "invalid_request", "accept is required")
		return
	}
	invitation, err := h.service.RespondInvitation(c.Request.Context(), user, id, *request.Accept)
	switch {
	case errors.Is(err, conversation.ErrInvitationNotFound):
		writeError(c, 404, "not_found", "invitation not found")
	case errors.Is(err, conversation.ErrInvitationResolved), errors.Is(err, conversation.ErrGroupFull):
		writeError(c, 409, "conflict", err.Error())
	case errors.Is(err, conversation.ErrNotGroupAdmin):
		writeError(c, 403, "forbidden", "inviter is no longer an administrator")
	case err != nil:
		writeError(c, 500, "internal_error", "internal server error")
	default:
		writeJSON(c, 200, invitation)
	}
}
