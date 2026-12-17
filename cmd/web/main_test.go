package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"goim/internal/auth"
)

func TestSessionAndWebSocketProxy(t *testing.T) {
	token, err := auth.NewTokenManager("key", time.Hour).Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/auth/login" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"token": token})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"conversations":[]}`))
	}))
	defer api.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_, msg, err := ws.ReadMessage()
		if err == nil {
			ws.WriteMessage(websocket.TextMessage, msg)
		}
	}))
	defer gateway.Close()
	a, _ := url.Parse(api.URL)
	g, _ := url.Parse(gateway.URL)
	web := httptest.NewServer(newWebHandler(a, g))
	defer web.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	response, err := client.Post(web.URL+"/session/login", "application/json", strings.NewReader(`{"email":"a","password":"b"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 || strings.Contains(string(body), token) || !strings.Contains(string(body), `"user_id":42`) {
		t.Fatalf("login %d %s", response.StatusCode, body)
	}
	response, err = client.Get(web.URL + "/v1/conversations")
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("proxy: %v %v", response, err)
	}
	response.Body.Close()
	u, _ := url.Parse(web.URL)
	cookies := jar.Cookies(u)
	header := http.Header{}
	for _, c := range cookies {
		header.Add("Cookie", c.String())
	}
	header.Set("Origin", web.URL)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(web.URL, "http")+"/ws", header)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if err = ws.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := ws.ReadMessage()
	if err != nil || string(msg) != "hello" {
		t.Fatalf("echo %q %v", msg, err)
	}
}

func TestRejectsCrossOriginSessionMutation(t *testing.T) {
	target, _ := url.Parse("http://localhost:1")
	handler := newWebHandler(target, target)
	request := httptest.NewRequest(http.MethodPost, "http://localhost/session/logout", strings.NewReader("{}"))
	request.Header.Set("Origin", "http://other.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
}
