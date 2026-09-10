package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"goim/internal/auth"
	"goim/internal/transport/httpapi"
)

func TestAuthRejectsOversizedBodiesIncludingChunkedAndTrailingBytes(t *testing.T) {
	for _, endpoint := range []string{"register", "login"} {
		for _, chunked := range []bool{false, true} {
			for _, body := range []string{`{"email":"` + strings.Repeat("a", 32768) + `","password":"secret"}`, `{"email":"a@b.test","password":"secret"}` + strings.Repeat(" ", 32768)} {
				router, _ := newRouter(t)
				req := newJSONRequest("POST", "/v1/auth/"+endpoint, body)
				if chunked {
					req.ContentLength = -1
					req.TransferEncoding = []string{"chunked"}
				}
				rr := httptest.NewRecorder()
				router.ServeHTTP(rr, req)
				if rr.Code != http.StatusRequestEntityTooLarge {
					t.Fatalf("%s chunked=%t status=%d want 413; %s", endpoint, chunked, rr.Code, rr.Body.String())
				}
			}
		}
	}
}

func TestRegisterCreatesUser(t *testing.T) {
	router, _ := newRouter(t)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, newJSONRequest("POST", "/v1/auth/register", `{"email":"a@b.test","password":"correct horse","display_name":"Alice"}`))

	if rr.Code != http.StatusCreated {
		t.Fatalf("register status = %d, want %d; body=%s", rr.Code, http.StatusCreated, rr.Body.String())
	}
	var response struct {
		User struct {
			ID          uint64 `json:"id"`
			Email       string `json:"email"`
			DisplayName string `json:"display_name"`
		} `json:"user"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	if response.User.ID == 0 || response.User.Email != "a@b.test" || response.User.DisplayName != "Alice" {
		t.Fatalf("register response user = %+v, want created public user", response.User)
	}
}

func TestLoginReturnsBearerToken(t *testing.T) {
	router, service := newRouter(t)
	if _, err := service.Register(context.Background(), "a@b.test", "correct horse", "Alice"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, newJSONRequest("POST", "/v1/auth/login", `{"email":"a@b.test","password":"correct horse"}`))

	if rr.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d; body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var response struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if response.Token == "" {
		t.Fatal("login response token is empty")
	}
}

func TestLoginInvalidCredentialsUsesStableError(t *testing.T) {
	router, _ := newRouter(t)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, newJSONRequest("POST", "/v1/auth/login", `{"email":"missing@b.test","password":"wrong"}`))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("login status = %d, want %d; body=%s", rr.Code, http.StatusUnauthorized, rr.Body.String())
	}
	if got, want := rr.Body.String(), "{\"code\":\"invalid_credentials\",\"message\":\"invalid email or password\"}\n"; got != want {
		t.Fatalf("login error = %s, want %s", got, want)
	}
}

func TestRequireUserRejectsMissingBearerToken(t *testing.T) {
	router, _ := newRouter(t)
	rr := httptest.NewRecorder()

	router.ServeHTTP(rr, newJSONRequest("GET", "/v1/me", ""))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("protected status = %d, want %d; body=%s", rr.Code, http.StatusUnauthorized, rr.Body.String())
	}
	if got, want := rr.Body.String(), "{\"code\":\"unauthenticated\",\"message\":\"authentication required\"}\n"; got != want {
		t.Fatalf("protected error = %s, want %s", got, want)
	}
}

func TestRequireUserAddsNumericPrincipalToContext(t *testing.T) {
	tokens := auth.NewTokenManager("test-signing-key", time.Hour)
	token, err := tokens.Issue(42)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	var receivedUserID uint64
	handler := httpapi.RequireUser(tokens, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		receivedUserID, ok = auth.UserIDFromContext(r.Context())
		if !ok {
			t.Fatal("UserIDFromContext() did not return a principal")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	req := newJSONRequest("GET", "/v1/me", "")
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("protected status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if receivedUserID != 42 {
		t.Fatalf("context user ID = %d, want 42", receivedUserID)
	}
}

func newRouter(t *testing.T) (http.Handler, *auth.Service) {
	t.Helper()
	users := &memoryUsers{}
	tokens := auth.NewTokenManager("test-signing-key", time.Hour)
	service := auth.NewService(users, tokens)
	return httpapi.NewRouter(service, tokens, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserIDFromContext(r.Context()); !ok {
			t.Error(w, "principal missing", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})), service
}

func newJSONRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

type memoryUsers struct{ user auth.User }

func (m *memoryUsers) Create(_ context.Context, email, passwordHash, displayName string) (auth.User, error) {
	if m.user.ID != 0 {
		return auth.User{}, auth.ErrEmailAlreadyRegistered
	}
	m.user = auth.User{ID: 1, Email: email, PasswordHash: passwordHash, DisplayName: displayName}
	return m.user, nil
}

func (m *memoryUsers) FindByEmail(_ context.Context, email string) (auth.User, error) {
	if m.user.ID == 0 || m.user.Email != email {
		return auth.User{}, auth.ErrUserNotFound
	}
	return m.user, nil
}

var _ auth.UserStore = (*memoryUsers)(nil)
