package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"goim/internal/auth"
	"goim/internal/conversation"
)

type groupHandler struct {
	service *conversation.Service
}

type createGroupRequest struct {
	MemberIDs []uint64 `json:"member_ids"`
}

func (h *groupHandler) create(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	var request createGroupRequest
	if json.NewDecoder(c.Request.Body).Decode(&request) != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	group, err := h.service.CreateGroup(c.Request.Context(), userID, request.MemberIDs)
	if errors.Is(err, conversation.ErrInvalidMember) {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	writeJSON(c, http.StatusCreated, struct {
		Conversation publicConversation `json:"conversation"`
	}{Conversation: newPublicConversation(group)})
}

type addGroupMemberRequest struct {
	UserID uint64 `json:"user_id"`
}

func (h *groupHandler) addMember(c *gin.Context) {
	actorID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	var request addGroupMemberRequest
	if json.NewDecoder(c.Request.Body).Decode(&request) != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	err := h.service.AddMember(c.Request.Context(), actorID, conversationID, request.UserID)
	if errors.Is(err, conversation.ErrNotGroupAdmin) || errors.Is(err, conversation.ErrNotMember) {
		writeError(c, http.StatusForbidden, "forbidden", "group administrator required")
		return
	}
	if errors.Is(err, conversation.ErrNotGroup) || errors.Is(err, conversation.ErrInvalidMember) || errors.Is(err, conversation.ErrConversationNotFound) {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	c.Status(http.StatusNoContent)
}
