package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"goim/internal/auth"
	"goim/internal/conversation"
)

type groupHandler struct {
	service *conversation.Service
}

type createGroupRequest struct {
	MemberIDs []uint64 `json:"member_ids"`
}

func (h *groupHandler) create(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	var request createGroupRequest
	if json.NewDecoder(r.Body).Decode(&request) != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	group, err := h.service.CreateGroup(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	for _, memberID := range request.MemberIDs {
		if memberID == userID {
			continue
		}
		if err := h.service.AddMember(r.Context(), userID, group.ID, memberID); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
			return
		}
	}
	writeJSON(w, http.StatusCreated, struct {
		Conversation publicConversation `json:"conversation"`
	}{Conversation: newPublicConversation(group)})
}

type addGroupMemberRequest struct {
	UserID uint64 `json:"user_id"`
}

func (h *groupHandler) addMember(w http.ResponseWriter, r *http.Request) {
	actorID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	var request addGroupMemberRequest
	if json.NewDecoder(r.Body).Decode(&request) != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	err := h.service.AddMember(r.Context(), actorID, conversationID, request.UserID)
	if errors.Is(err, conversation.ErrNotGroupAdmin) || errors.Is(err, conversation.ErrNotMember) {
		writeError(w, http.StatusForbidden, "forbidden", "group administrator required")
		return
	}
	if errors.Is(err, conversation.ErrNotGroup) || errors.Is(err, conversation.ErrInvalidMember) || errors.Is(err, conversation.ErrConversationNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
