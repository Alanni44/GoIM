package httpapi_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGroupBodyIsBoundedBeforeCreatingGroup(t *testing.T) {
	store := &httpConversationStore{member: true}
	router, token := newConversationRouter(t, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/groups", strings.NewReader(`{"member_ids":[2],"padding":"`+strings.Repeat("x", 40000)+`"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	if rr.Code != http.StatusRequestEntityTooLarge || store.createGroupCalls != 0 {
		t.Fatalf("status=%d calls=%d", rr.Code, store.createGroupCalls)
	}
}

func TestGroupRejectsExcessiveMemberCount(t *testing.T) {
	store := &httpConversationStore{}
	router, token := newConversationRouter(t, store)
	body := []byte(`{"member_ids":[` + strings.Repeat("2,", 1000) + `2]}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/groups", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest || store.createGroupCalls != 0 {
		t.Fatalf("status=%d calls=%d", rr.Code, store.createGroupCalls)
	}
}
