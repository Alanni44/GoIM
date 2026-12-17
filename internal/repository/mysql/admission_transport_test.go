package mysql

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"goim/internal/auth"
	"goim/internal/conversation"
	"goim/internal/gateway"
	"goim/internal/transport/httpapi"
	ws "goim/internal/transport/ws"
)

func TestGroupInvitationHTTPAndWebSocketVisibility(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 102)
	ctx := context.Background()
	s := conversation.NewService(NewConversationMemberRepository(db))
	ids := make([]uint64, 99)
	for i := range ids {
		ids[i] = uint64(i + 2)
	}
	g, err := s.CreateGroup(ctx, 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	messages := NewMessageRepository(db)
	if _, err := messages.Send(ctx, 1, "before", g.ID, "secret before join"); err != nil {
		t.Fatal(err)
	}
	tokens := auth.NewTokenManager("transport-tests", time.Hour)
	router := httpapi.NewRouter(nil, tokens, nil, s)
	request := func(user uint64, method, path, body string) *httptest.ResponseRecorder {
		token, _ := tokens.Issue(user)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		return rr
	}
	rr := request(1, "POST", fmt.Sprintf("/v1/groups/%d/members", g.ID), `{"user_id":101}`)
	if rr.Code != 202 {
		t.Fatalf("invite=%d %s", rr.Code, rr.Body)
	}
	var admission conversation.Admission
	if err := json.Unmarshal(rr.Body.Bytes(), &admission); err != nil || admission.Invitation == nil {
		t.Fatalf("admission=%+v %v", admission, err)
	}
	inv := admission.Invitation.ID
	history := fmt.Sprintf("/v1/conversations/%d/messages", g.ID)
	if rr := request(101, "GET", history, ""); rr.Code != 403 {
		t.Fatalf("pending user read history: %d", rr.Code)
	}
	if rr := request(102, "GET", "/v1/group-invitations", ""); rr.Code != 200 || strings.Contains(rr.Body.String(), "PENDING") {
		t.Fatalf("foreign invitations=%s", rr.Body)
	}
	if rr := request(101, "GET", "/v1/group-invitations", ""); rr.Code != 200 || !strings.Contains(rr.Body.String(), "PENDING") {
		t.Fatalf("missing own invitation=%s", rr.Body)
	}
	path := fmt.Sprintf("/v1/group-invitations/%d", inv)
	if rr := request(102, "PUT", path, `{"accept":true}`); rr.Code != 404 {
		t.Fatalf("foreign accept=%d", rr.Code)
	}
	if rr := request(101, "PUT", path, `{"accept":true}`); rr.Code != 200 {
		t.Fatalf("accept=%d %s", rr.Code, rr.Body)
	}
	if rr := request(101, "PUT", path, `{"accept":true}`); rr.Code != 200 {
		t.Fatalf("retry accept=%d", rr.Code)
	}
	if rr := request(101, "GET", history, ""); rr.Code != 200 || rr.Body.String() != "{\"messages\":[]}\n" {
		t.Fatalf("old history visible: %s", rr.Body)
	}
	if _, err := messages.Send(ctx, 1, "after", g.ID, "visible after join"); err != nil {
		t.Fatal(err)
	}
	if rr := request(101, "GET", history, ""); rr.Code != 200 || strings.Contains(rr.Body.String(), "secret before join") || !strings.Contains(rr.Body.String(), "visible after join") {
		t.Fatalf("HTTP history=%s", rr.Body)
	}
	gr := gin.New()
	manager := gateway.NewManager()
	gr.GET("/ws", gateway.NewHandler(manager, tokens, gateway.HandlerOptions{ConversationService: s}))
	server := httptest.NewServer(gr)
	defer server.Close()
	token, _ := tokens.Issue(101)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", http.Header{"Authorization": []string{"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.WriteJSON(ws.Frame{Type: ws.TypeSync, ConversationID: g.ID}); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(ws.Frame{Type: ws.TypePing}); err != nil {
		t.Fatal(err)
	}
	var frame ws.MessageFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	if frame.Type != ws.TypeMessage || frame.Content != "visible after join" {
		t.Fatalf("SYNC leaked history: %+v", frame)
	}
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	if frame.Type != ws.TypePong {
		t.Fatalf("unexpected extra history: %+v", frame)
	}
}

func TestDeclinedInvitationCannotBeAcceptedOrReused(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 101)
	ctx := context.Background()
	r := NewConversationMemberRepository(db)
	s := conversation.NewService(r)
	ids := make([]uint64, 99)
	for i := range ids {
		ids[i] = uint64(i + 2)
	}
	g, err := s.CreateGroup(ctx, 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.InviteMember(ctx, 1, g.ID, 101)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.InviteMember(ctx, 1, g.ID, 101)
	if err != nil || again.Invitation.ID != first.Invitation.ID {
		t.Fatalf("pending duplicate=%+v %v", again, err)
	}
	if _, err := s.RespondInvitation(ctx, 101, first.Invitation.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RespondInvitation(ctx, 101, first.Invitation.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RespondInvitation(ctx, 101, first.Invitation.ID, true); err == nil {
		t.Fatal("declined invitation accepted")
	}
	fresh, err := s.InviteMember(ctx, 1, g.ID, 101)
	if err != nil || fresh.Invitation.ID == first.Invitation.ID {
		t.Fatalf("reinvite reused obsolete consent: %+v %v", fresh, err)
	}
	if _, err := s.RespondInvitation(ctx, 101, first.Invitation.ID, true); err == nil {
		t.Fatal("old request accepted fresh invitation")
	}
}
