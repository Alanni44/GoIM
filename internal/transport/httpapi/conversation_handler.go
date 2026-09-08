package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"goim/internal/auth"
	"goim/internal/conversation"
)

type conversationHandler struct {
	service *conversation.Service
}

type createDirectRequest struct {
	PeerID uint64 `json:"peer_id"`
}

func (h *conversationHandler) createDirect(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	var request createDirectRequest
	if json.NewDecoder(r.Body).Decode(&request) != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	value, err := h.service.CreateDirect(r.Context(), userID, request.PeerID)
	if errors.Is(err, conversation.ErrInvalidMember) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Conversation publicConversation `json:"conversation"`
	}{Conversation: newPublicConversation(value)})
}

func (h *conversationHandler) listMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	after, ok := queryUint64(r, "after_sequence", 0)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	limit, ok := queryLimit(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	messages, err := h.service.ListMessages(r.Context(), userID, conversationID, after, limit)
	if errors.Is(err, conversation.ErrNotMember) {
		writeError(w, http.StatusForbidden, "forbidden", "conversation membership required")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	response := make([]publicMessage, 0, len(messages))
	for _, message := range messages {
		response = append(response, newPublicMessage(message))
	}
	writeJSON(w, http.StatusOK, struct {
		Messages []publicMessage `json:"messages"`
	}{Messages: response})
}

type publicConversation struct {
	ID   uint64            `json:"id"`
	Type conversation.Type `json:"type"`
}

func newPublicConversation(value conversation.Conversation) publicConversation {
	return publicConversation{ID: value.ID, Type: value.Type}
}

type publicMessage struct {
	ID             uint64 `json:"id"`
	ConversationID uint64 `json:"conversation_id"`
	Sequence       uint64 `json:"sequence"`
	SenderID       uint64 `json:"sender_id"`
	Content        string `json:"content"`
}

func newPublicMessage(value conversation.Message) publicMessage {
	return publicMessage{ID: value.ID, ConversationID: value.ConversationID, Sequence: value.Sequence, SenderID: value.SenderID, Content: value.Content}
}

func pathUint64(r *http.Request, name string) (uint64, bool) {
	value, err := strconv.ParseUint(r.PathValue(name), 10, 64)
	return value, err == nil && value != 0
}

func queryUint64(r *http.Request, name string, fallback uint64) (uint64, bool) {
	value := r.URL.Query().Get(name)
	if value == "" {
		return fallback, true
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	return parsed, err == nil
}

func queryLimit(r *http.Request) (int, bool) {
	value := r.URL.Query().Get("limit")
	if value == "" {
		return 100, true
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 0 {
		return 0, false
	}
	if limit == 0 || limit > 100 {
		return 100, true
	}
	return limit, true
}
