package httpapi_test

import (
	"context"
	"fmt"
	"goim/internal/auth"
	"goim/internal/transport/httpapi"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type aliasUsers struct{}

func (aliasUsers) Create(context.Context, string, string, string) (auth.User, error) {
	return auth.User{}, auth.ErrEmailAlreadyRegistered
}
func (aliasUsers) FindByEmail(context.Context, string) (auth.User, error) {
	return auth.User{ID: 7, Email: "victim@example.com", PasswordHash: "invalid"}, nil
}

func TestAccountRateLimitUsesResolvedUserAcrossDatabaseAliases(t *testing.T) {
	tokens := auth.NewTokenManager("key", time.Hour)
	router := httpapi.NewRouter(auth.NewService(aliasUsers{}, tokens), tokens, nil)
	var code int
	for i := 0; i < 11; i++ {
		email := "v" + strings.Repeat("\u0301", i) + "ictim@example.com"
		req := newJSONRequest("POST", "/v1/auth/login", fmt.Sprintf(`{"email":%q,"password":"wrong"}`, email))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		code = rr.Code
	}
	if code != http.StatusTooManyRequests {
		t.Fatalf("database account aliases bypass limit: %d", code)
	}
}

func TestLoginSourceLimitIgnoresForgedForwardingHeaders(t *testing.T) {
	router, _ := newRouter(t)
	var code int
	for i := 0; i < 61; i++ {
		req := newJSONRequest("POST", "/v1/auth/login", `{`)
		req.RemoteAddr = "192.0.2.10:1234"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i))
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		code = rr.Code
	}
	if code != http.StatusTooManyRequests {
		t.Fatalf("status=%d; source could bypass limit", code)
	}
}

func TestLoginAccountLimitSpansDifferentSources(t *testing.T) {
	router, _ := newRouter(t)
	var code int
	for i := 0; i < 11; i++ {
		email := "Victim@example.com"
		if i%2 == 0 {
			email = " victim@EXAMPLE.COM "
		}
		req := newJSONRequest("POST", "/v1/auth/login", fmt.Sprintf(`{"email":%q,"password":"wrong"}`, email))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		code = rr.Code
	}
	if code != http.StatusTooManyRequests {
		t.Fatalf("status=%d; account limit bypassed", code)
	}
}

func TestGroupMutationRateIsPerActor(t *testing.T) {
	store := &httpConversationStore{}
	router, token := newConversationRouter(t, store)
	var code int
	for i := 0; i < 31; i++ {
		req := newJSONRequest("POST", "/v1/groups", `{"member_ids":[]}`)
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		code = rr.Code
	}
	if code != http.StatusTooManyRequests {
		t.Fatalf("status=%d; group creation unbounded", code)
	}
}
