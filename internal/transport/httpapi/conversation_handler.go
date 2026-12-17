package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"goim/internal/auth"
	"goim/internal/conversation"
)

type conversationHandler struct {
	service *conversation.Service
}

type createDirectRequest struct {
	PeerID uint64 `json:"peer_id"`
}

func (h *conversationHandler) createDirect(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	var request createDirectRequest
	if json.NewDecoder(c.Request.Body).Decode(&request) != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	value, err := h.service.CreateDirect(c.Request.Context(), userID, request.PeerID)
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
	}{Conversation: newPublicConversation(value)})
}

func (h *conversationHandler) listMessages(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	after, ok := queryUint64(c, "after_sequence", 0)
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	limit, ok := queryLimit(c)
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	messages, err := h.service.ListMessages(c.Request.Context(), userID, conversationID, after, limit)
	if errors.Is(err, conversation.ErrNotMember) {
		writeError(c, http.StatusForbidden, "forbidden", "conversation membership required")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	response := make([]publicMessage, 0, len(messages))
	for _, message := range messages {
		response = append(response, newPublicMessage(message))
	}
	writeJSON(c, http.StatusOK, struct {
		Messages []publicMessage `json:"messages"`
	}{Messages: response})
}

type markReadRequest struct {
	Sequence uint64 `json:"sequence"`
}

func (h *conversationHandler) markRead(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	var request markReadRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	var extra any
	if !errors.Is(decoder.Decode(&extra), io.EOF) {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	sequence, err := h.service.MarkRead(c.Request.Context(), userID, conversationID, request.Sequence)
	if errors.Is(err, conversation.ErrInvalidReadSequence) {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	if errors.Is(err, conversation.ErrNotMember) {
		writeError(c, http.StatusForbidden, "forbidden", "conversation membership required")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	writeJSON(c, http.StatusOK, struct {
		ConversationID   uint64 `json:"conversation_id"`
		LastReadSequence uint64 `json:"last_read_sequence"`
	}{ConversationID: conversationID, LastReadSequence: sequence})
}

type publicMemberReadState struct {
	UserID           uint64 `json:"user_id"`
	LastReadSequence uint64 `json:"last_read_sequence"`
}

func (h *conversationHandler) getReadState(c *gin.Context) {
	userID, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return
	}
	conversationID, ok := pathUint64(c, "id")
	if !ok {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	state, err := h.service.GetReadState(c.Request.Context(), userID, conversationID)
	if errors.Is(err, conversation.ErrNotMember) {
		writeError(c, http.StatusForbidden, "forbidden", "conversation membership required")
		return
	}
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	members := make([]publicMemberReadState, 0, len(state.Members))
	for _, member := range state.Members {
		members = append(members, publicMemberReadState{
			UserID: member.UserID, LastReadSequence: member.LastReadSequence,
		})
	}
	writeJSON(c, http.StatusOK, struct {
		ConversationID uint64                  `json:"conversation_id"`
		MaxSequence    uint64                  `json:"max_sequence"`
		Members        []publicMemberReadState `json:"members"`
	}{ConversationID: state.ConversationID, MaxSequence: state.MaxSequence, Members: members})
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

func pathUint64(c *gin.Context, name string) (uint64, bool) {
	value, err := strconv.ParseUint(c.Param(name), 10, 64)
	return value, err == nil && value != 0
}

func queryUint64(c *gin.Context, name string, fallback uint64) (uint64, bool) {
	value := c.Query(name)
	if value == "" {
		return fallback, true
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	return parsed, err == nil
}

func queryLimit(c *gin.Context) (int, bool) {
	value := c.Query("limit")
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

func (h *conversationHandler) listConversations(c *gin.Context) {
	userID, _ := auth.UserIDFromContext(c.Request.Context())
	values, err := h.service.ListUserConversations(c.Request.Context(), userID)
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
		return
	}
	if values == nil {
		values = []conversation.Summary{}
	}
	writeJSON(c, http.StatusOK, struct {
		Conversations []conversation.Summary `json:"conversations"`
	}{values})
}
