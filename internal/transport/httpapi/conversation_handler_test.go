package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"goim/internal/auth"
	"goim/internal/conversation"
	"goim/internal/transport/httpapi"
)

func TestConversationMessagesRejectNonMemberWithForbidden(t *testing.T) {
	conversations := &httpConversationStore{member: false}
	router, token := newConversationRouter(t, conversations)
	req := httptest.NewRequest(http.MethodGet, "/v1/conversations/7/messages?after_sequence=0&limit=100", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusForbidden, rr.Body.String())
	}
	if conversations.listCalls != 0 {
		t.Fatalf("message query calls = %d, want 0", conversations.listCalls)
	}
}

func TestConversationMessagesReturnAscendingSequencesAndClampLimit(t *testing.T) {
	conversations := &httpConversationStore{member: true, messages: []conversation.Message{
		{ID: 3, ConversationID: 7, Sequence: 3, SenderID: 1, Content: "third"},
		{ID: 2, ConversationID: 7, Sequence: 2, SenderID: 1, Content: "second"},
	}}
	router, token := newConversationRouter(t, conversations)
	req := httptest.NewRequest(http.MethodGet, "/v1/conversations/7/messages?after_sequence=1&limit=1000", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var response struct {
		Messages []struct {
			Sequence uint64 `json:"sequence"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Messages) != 2 || response.Messages[0].Sequence != 2 || response.Messages[1].Sequence != 3 {
		t.Fatalf("sequences = %#v, want [2 3]", response.Messages)
	}
	if conversations.limit != 100 {
		t.Fatalf("query limit = %d, want 100", conversations.limit)
	}
}

func newConversationRouter(t *testing.T, conversations *httpConversationStore) (http.Handler, string) {
	t.Helper()
	tokens := auth.NewTokenManager("test-signing-key", time.Hour)
	token, err := tokens.Issue(1)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	return httpapi.NewRouter(nil, tokens, nil, conversation.NewService(conversations)), token
}

type httpConversationStore struct {
	member    bool
	messages  []conversation.Message
	limit     int
	listCalls int
}

func (s *httpConversationStore) FindOrCreateDirect(context.Context, string, uint64, uint64) (conversation.Conversation, error) {
	return conversation.Conversation{}, nil
}
func (s *httpConversationStore) CreateGroup(context.Context, uint64) (conversation.Conversation, error) {
	return conversation.Conversation{}, nil
}
func (s *httpConversationStore) Conversation(context.Context, uint64) (conversation.Conversation, error) {
	return conversation.Conversation{ID: 7, Type: conversation.TypeGroup}, nil
}
func (s *httpConversationStore) MemberRole(context.Context, uint64, uint64) (conversation.Role, error) {
	if !s.member {
		return "", conversation.ErrNotMember
	}
	return conversation.RoleMember, nil
}
func (s *httpConversationStore) AddMember(context.Context, uint64, uint64, conversation.Role) error {
	return nil
}
func (s *httpConversationStore) ListMessages(_ context.Context, _ uint64, _ uint64, limit int) ([]conversation.Message, error) {
	s.listCalls++
	s.limit = limit
	return s.messages, nil
}

var _ conversation.Repository = (*httpConversationStore)(nil)
