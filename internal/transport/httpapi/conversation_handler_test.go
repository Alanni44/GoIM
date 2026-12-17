package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func TestConversationMessagesUsesGinPathAndQueryParameters(t *testing.T) {
	conversations := &httpConversationStore{member: true}
	router, token := newConversationRouter(t, conversations)
	req := httptest.NewRequest(http.MethodGet, "/v1/conversations/9/messages?after_sequence=2&limit=5", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if got, want := conversations.conversationID, uint64(9); got != want {
		t.Fatalf("conversation ID = %d, want %d", got, want)
	}
	if got, want := conversations.afterSequence, uint64(2); got != want {
		t.Fatalf("after sequence = %d, want %d", got, want)
	}
	if got, want := conversations.limit, 5; got != want {
		t.Fatalf("query limit = %d, want %d", got, want)
	}
}

func TestMarkConversationReadReturnsStoredSequence(t *testing.T) {
	store := &httpConversationStore{member: true, maxSequence: 12}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(`{"sequence":10}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	if got, want := rr.Body.String(), "{\"conversation_id\":7,\"last_read_sequence\":10}\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestMarkConversationReadRejectsFutureSequence(t *testing.T) {
	store := &httpConversationStore{member: true, maxSequence: 12}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(`{"sequence":13}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest || store.updateReadCalls != 0 {
		t.Fatalf("status = %d, update calls = %d; want 400, 0", rr.Code, store.updateReadCalls)
	}
}

func TestConversationReadStateReturnsOrderedMemberCursors(t *testing.T) {
	store := &httpConversationStore{
		member: true,
		readState: conversation.ReadState{
			ConversationID: 7,
			MaxSequence:    12,
			Members: []conversation.MemberReadState{
				{UserID: 2, LastReadSequence: 10},
				{UserID: 1, LastReadSequence: 12},
			},
		},
	}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/conversations/7/read-state", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var response struct {
		ConversationID uint64 `json:"conversation_id"`
		MaxSequence    uint64 `json:"max_sequence"`
		Members        []struct {
			UserID           uint64 `json:"user_id"`
			LastReadSequence uint64 `json:"last_read_sequence"`
		} `json:"members"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.ConversationID != 7 || response.MaxSequence != 12 ||
		len(response.Members) != 2 || response.Members[0].UserID != 1 || response.Members[1].UserID != 2 {
		t.Fatalf("response = %#v, want ordered members [1 2]", response)
	}
}

func TestConversationReadEndpointsRejectNonMember(t *testing.T) {
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodPut, path: "/v1/conversations/7/read", body: `{"sequence":1}`},
		{method: http.MethodGet, path: "/v1/conversations/7/read-state"},
	}
	for _, testCase := range tests {
		t.Run(testCase.method+testCase.path, func(t *testing.T) {
			store := &httpConversationStore{member: false, maxSequence: 1}
			router, token := newConversationRouter(t, store)
			req := httptest.NewRequest(testCase.method, testCase.path, bytes.NewBufferString(testCase.body))
			req.Header.Set("Authorization", "Bearer "+token)
			rr := httptest.NewRecorder()

			router.ServeHTTP(rr, req)

			if rr.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body=%s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestMarkConversationReadRejectsInvalidBody(t *testing.T) {
	for _, body := range []string{`{"sequence":0}`, `{"sequence":`} {
		store := &httpConversationStore{member: true, maxSequence: 12}
		router, token := newConversationRouter(t, store)
		req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()

		router.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status = %d, want 400; response=%s", body, rr.Code, rr.Body.String())
		}
		if got, want := rr.Body.String(), "{\"code\":\"invalid_request\",\"message\":\"invalid request\"}\n"; got != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
	}
}

func TestMarkConversationReadRejectsTrailingJSON(t *testing.T) {
	for _, body := range []string{`{"sequence":1}garbage`, `{"sequence":1} {"sequence":2}`} {
		store := &httpConversationStore{member: true, maxSequence: 12}
		router, token := newConversationRouter(t, store)
		req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()

		router.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status = %d, want 400; response=%s", body, rr.Code, rr.Body.String())
		}
		if store.updateReadCalls != 0 {
			t.Fatalf("body %q: update calls = %d, want 0", body, store.updateReadCalls)
		}
		if got, want := rr.Body.String(), "{\"code\":\"invalid_request\",\"message\":\"invalid request\"}\n"; got != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
	}
}

func TestMarkConversationReadRejectsUnknownField(t *testing.T) {
	store := &httpConversationStore{member: true, maxSequence: 12}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPut, "/v1/conversations/7/read", bytes.NewBufferString(`{"sequence":1,"unexpected":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; response=%s", rr.Code, rr.Body.String())
	}
	if store.updateReadCalls != 0 {
		t.Fatalf("update calls = %d, want 0", store.updateReadCalls)
	}
	if got, want := rr.Body.String(), "{\"code\":\"invalid_request\",\"message\":\"invalid request\"}\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestConversationReadEndpointsMapRepositoryFailure(t *testing.T) {
	tests := []struct {
		method string
		path   string
		body   string
		store  *httpConversationStore
	}{
		{
			method: http.MethodPut,
			path:   "/v1/conversations/7/read",
			body:   `{"sequence":1}`,
			store:  &httpConversationStore{member: true, maxSequence: 1, updateReadErr: errors.New("database unavailable")},
		},
		{
			method: http.MethodGet,
			path:   "/v1/conversations/7/read-state",
			store:  &httpConversationStore{member: true, readStateErr: errors.New("database unavailable")},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.method+testCase.path, func(t *testing.T) {
			router, token := newConversationRouter(t, testCase.store)
			req := httptest.NewRequest(testCase.method, testCase.path, bytes.NewBufferString(testCase.body))
			req.Header.Set("Authorization", "Bearer "+token)
			rr := httptest.NewRecorder()

			router.ServeHTTP(rr, req)

			if rr.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", rr.Code, rr.Body.String())
			}
			if got, want := rr.Body.String(), "{\"code\":\"internal_error\",\"message\":\"internal server error\"}\n"; got != want {
				t.Fatalf("body = %q, want %q", got, want)
			}
		})
	}
}

func TestAddGroupMemberDoesNotRevealWhetherGroupExists(t *testing.T) {
	for _, testCase := range []struct {
		name            string
		conversationErr error
	}{
		{name: "existing group", conversationErr: nil},
		{name: "missing group", conversationErr: conversation.ErrConversationNotFound},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store := &httpConversationStore{member: false, conversationErr: testCase.conversationErr}
			router, token := newConversationRouter(t, store)
			req := httptest.NewRequest(http.MethodPost, "/v1/groups/7/members", bytes.NewBufferString(`{"user_id":2}`))
			req.Header.Set("Authorization", "Bearer "+token)
			rr := httptest.NewRecorder()

			router.ServeHTTP(rr, req)

			if rr.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusForbidden, rr.Body.String())
			}
			if got, want := rr.Body.String(), "{\"code\":\"forbidden\",\"message\":\"group administrator required\"}\n"; got != want {
				t.Fatalf("body = %q, want %q", got, want)
			}
		})
	}
}

func TestCreateGroupRejectsInvalidInitialMemberWithoutPersistence(t *testing.T) {
	store := &httpConversationStore{member: true}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/groups", bytes.NewBufferString(`{"member_ids":[2,0]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
	if store.createGroupCalls != 0 {
		t.Fatalf("persisted groups = %d, want 0", store.createGroupCalls)
	}
}

func TestCreateGroupMapsRepositoryFailureToServerError(t *testing.T) {
	store := &httpConversationStore{member: true, createGroupErr: errors.New("database unavailable")}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/groups", bytes.NewBufferString(`{"member_ids":[2]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusInternalServerError, rr.Body.String())
	}
}

func TestCreateGroupCreatesOwnerAndInitialMembersInOneCall(t *testing.T) {
	store := &httpConversationStore{member: true}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/groups", bytes.NewBufferString(`{"member_ids":[2,3]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body=%s", rr.Code, http.StatusCreated, rr.Body.String())
	}
	if store.createGroupCalls != 1 {
		t.Fatalf("create group calls = %d, want 1", store.createGroupCalls)
	}
	if got, want := store.ownerID, uint64(1); got != want {
		t.Fatalf("owner ID = %d, want %d", got, want)
	}
	if got, want := store.memberIDs, []uint64{2, 3}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("member IDs = %v, want %v", got, want)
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
	member           bool
	messages         []conversation.Message
	limit            int
	listCalls        int
	conversationID   uint64
	afterSequence    uint64
	maxSequence      uint64
	lastReadSequence uint64
	updateReadCalls  int
	readState        conversation.ReadState
	updateReadErr    error
	readStateErr     error

	conversationErr  error
	createGroupErr   error
	createGroupCalls int
	ownerID          uint64
	memberIDs        []uint64
}

func (s *httpConversationStore) FindOrCreateDirect(context.Context, string, uint64, uint64) (conversation.Conversation, error) {
	return conversation.Conversation{}, nil
}
func (s *httpConversationStore) CreateGroup(_ context.Context, ownerID uint64, memberIDs []uint64) (conversation.Conversation, error) {
	s.createGroupCalls++
	s.ownerID = ownerID
	s.memberIDs = append([]uint64(nil), memberIDs...)
	if s.createGroupErr != nil {
		return conversation.Conversation{}, s.createGroupErr
	}
	return conversation.Conversation{ID: 7, Type: conversation.TypeGroup}, nil
}
func (s *httpConversationStore) Conversation(context.Context, uint64) (conversation.Conversation, error) {
	if s.conversationErr != nil {
		return conversation.Conversation{}, s.conversationErr
	}
	return conversation.Conversation{ID: 7, Type: conversation.TypeGroup, MaxSequence: s.maxSequence}, nil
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
func (s *httpConversationStore) ListMessages(_ context.Context, conversationID, afterSequence uint64, limit int) ([]conversation.Message, error) {
	s.listCalls++
	s.conversationID = conversationID
	s.afterSequence = afterSequence
	s.limit = limit
	return s.messages, nil
}

func (s *httpConversationStore) UpdateLastReadSequence(_ context.Context, _, _ uint64, sequence uint64) (uint64, error) {
	s.updateReadCalls++
	if s.updateReadErr != nil {
		return 0, s.updateReadErr
	}
	if sequence > s.lastReadSequence {
		s.lastReadSequence = sequence
	}
	return s.lastReadSequence, nil
}

func (s *httpConversationStore) ReadState(context.Context, uint64) (conversation.ReadState, error) {
	if s.readStateErr != nil {
		return conversation.ReadState{}, s.readStateErr
	}
	return s.readState, nil
}

var _ conversation.Repository = (*httpConversationStore)(nil)

func (s *httpConversationStore) MemberHistoryBoundary(context.Context, uint64, uint64) (uint64, error) {
	return 0, nil
}

func (r *httpConversationStore) ListUserConversations(context.Context, uint64) ([]conversation.Summary, error) {
	return nil, nil
}
