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

	"github.com/gin-gonic/gin"

	"goim/internal/auth"
	"goim/internal/transport/httpapi"
)

func TestNewRouterReturnsGinEngine(t *testing.T) {
	router, _ := newRouter(t)
	if _, ok := any(router).(*gin.Engine); !ok {
		t.Fatalf("router type = %T, want *gin.Engine", router)
	}
}

func TestNewRouterPreservesServeMuxRouteNormalization(t *testing.T) {
	router, _ := newRouter(t)
	baseline := http.NewServeMux()
	baseline.HandleFunc("POST /v1/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	for _, testCase := range []struct {
		name   string
		method string
		path   string
	}{
		{name: "method not allowed", method: http.MethodGet, path: "/v1/auth/login"},
		{name: "trailing slash", method: http.MethodPost, path: "/v1/auth/login/"},
		{name: "duplicate slash", method: http.MethodPost, path: "/v1/auth//login"},
		{name: "dot segment", method: http.MethodPost, path: "/v1/auth/./login"},
		{name: "parent segment", method: http.MethodPost, path: "/v1/auth/example/../login"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.path, nil)
			want := httptest.NewRecorder()
			baseline.ServeHTTP(want, request)

			got := httptest.NewRecorder()
			router.ServeHTTP(got, request)

			if got.Code != want.Code {
				t.Fatalf("%s %s status = %d, want ServeMux status %d", testCase.method, testCase.path, got.Code, want.Code)
			}
			if got.Header().Get("Allow") != want.Header().Get("Allow") {
				t.Fatalf("%s %s Allow = %q, want %q", testCase.method, testCase.path, got.Header().Get("Allow"), want.Header().Get("Allow"))
			}
			if got.Header().Get("Location") != want.Header().Get("Location") {
				t.Fatalf("%s %s Location = %q, want %q", testCase.method, testCase.path, got.Header().Get("Location"), want.Header().Get("Location"))
			}
		})
	}
}

func TestNewRouterPreservesServeMuxHeadRoutes(t *testing.T) {
	tokens := auth.NewTokenManager("test-signing-key", time.Hour)
	token, err := tokens.Issue(1)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	meRouter := httpapi.NewRouter(nil, tokens, func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	conversationRouter, conversationToken := newConversationRouter(t, &httpConversationStore{member: true})

	for _, testCase := range []struct {
		name   string
		path   string
		status int
		router http.Handler
		token  string
	}{
		{name: "me", path: "/v1/me", status: http.StatusNoContent, router: meRouter, token: token},
		{name: "conversation messages", path: "/v1/conversations/7/messages", status: http.StatusOK, router: conversationRouter, token: conversationToken},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			baseline := http.NewServeMux()
			baseline.HandleFunc("GET "+testCase.path, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(testCase.status)
			})
			want := httptest.NewRecorder()
			baseline.ServeHTTP(want, httptest.NewRequest(http.MethodHead, testCase.path, nil))

			request := httptest.NewRequest(http.MethodHead, testCase.path, nil)
			request.Header.Set("Authorization", "Bearer "+testCase.token)
			got := httptest.NewRecorder()
			testCase.router.ServeHTTP(got, request)
			if got.Code != want.Code {
				t.Fatalf("HEAD %s status = %d, want ServeMux status %d", testCase.path, got.Code, want.Code)
			}

			unauthenticated := httptest.NewRecorder()
			testCase.router.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodHead, testCase.path, nil))
			if unauthenticated.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated HEAD %s status = %d, want %d", testCase.path, unauthenticated.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestNewRouterMatchesServeMuxForEscapedRouteSegments(t *testing.T) {
	conversationRouter, token := newConversationRouter(t, &httpConversationStore{member: true})
	conversationBaseline := http.NewServeMux()
	conversationBaseline.HandleFunc("GET /v1/conversations/{id}/messages", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "7/8":
			w.WriteHeader(http.StatusBadRequest)
		case "70":
			w.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected ServeMux path value %q", r.PathValue("id"))
		}
	})

	authRouter, authService := newRouter(t)
	if _, err := authService.Register(context.Background(), "escaped@b.test", "correct horse", "Escaped"); err != nil {
		t.Fatalf("seed auth user: %v", err)
	}
	authBaseline := http.NewServeMux()
	authBaseline.HandleFunc("POST /v1/auth/login", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	for _, testCase := range []struct {
		name     string
		method   string
		path     string
		router   http.Handler
		baseline http.Handler
		token    string
		body     string
	}{
		{"escaped conversation ID", http.MethodGet, "/v1/conversations/7%2F8/messages", conversationRouter, conversationBaseline, token, ""},
		{"escaped digit in conversation ID", http.MethodGet, "/v1/conversations/7%30/messages", conversationRouter, conversationBaseline, token, ""},
		{"escaped static auth segment", http.MethodPost, "/v1%2Fauth/login", authRouter, authBaseline, "", ""},
		{"escaped ordinary auth segment", http.MethodPost, "/v1/%61uth/login", authRouter, authBaseline, "", `{"email":"escaped@b.test","password":"correct horse"}`},
		{"escaped dot segments", http.MethodPost, "/v1/%2e%2e/v1/auth/login", authRouter, authBaseline, "", ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			wantRequest := newJSONRequest(testCase.method, testCase.path, testCase.body)
			want := httptest.NewRecorder()
			testCase.baseline.ServeHTTP(want, wantRequest)

			gotRequest := newJSONRequest(testCase.method, testCase.path, testCase.body)
			if testCase.token != "" {
				gotRequest.Header.Set("Authorization", "Bearer "+testCase.token)
			}
			got := httptest.NewRecorder()
			testCase.router.ServeHTTP(got, gotRequest)
			if got.Code != want.Code {
				t.Fatalf("%s %s status = %d, want ServeMux status %d", testCase.method, testCase.path, got.Code, want.Code)
			}
		})
	}
}

func TestNewRouterMatchesServeMuxErrorResponseContract(t *testing.T) {
	router, _ := newRouter(t)
	baseline := http.NewServeMux()
	baseline.HandleFunc("POST /v1/auth/login", func(http.ResponseWriter, *http.Request) {})

	for _, testCase := range []struct {
		name   string
		method string
		path   string
	}{
		{"not found", http.MethodGet, "/missing"},
		{"method not allowed", http.MethodGet, "/v1/auth/login"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.path, nil)
			want := httptest.NewRecorder()
			baseline.ServeHTTP(want, request)
			got := httptest.NewRecorder()
			router.ServeHTTP(got, request)
			if got.Code != want.Code || got.Body.String() != want.Body.String() || got.Header().Get("Allow") != want.Header().Get("Allow") || got.Header().Get("Content-Type") != want.Header().Get("Content-Type") || got.Header().Get("X-Content-Type-Options") != want.Header().Get("X-Content-Type-Options") {
				t.Fatalf("%s got status=%d body=%q Allow=%q Content-Type=%q X-Content-Type-Options=%q; want status=%d body=%q Allow=%q Content-Type=%q X-Content-Type-Options=%q", testCase.name, got.Code, got.Body.String(), got.Header().Get("Allow"), got.Header().Get("Content-Type"), got.Header().Get("X-Content-Type-Options"), want.Code, want.Body.String(), want.Header().Get("Allow"), want.Header().Get("Content-Type"), want.Header().Get("X-Content-Type-Options"))
			}
		})
	}
}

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
	if got, want := rr.Header().Get("Content-Type"), "application/json"; got != want {
		t.Fatalf("register Content-Type = %q, want %q", got, want)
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
	if got, want := rr.Body.String(), "{\"user\":{\"id\":1,\"email\":\"a@b.test\",\"display_name\":\"Alice\"}}\n"; got != want {
		t.Fatalf("register response = %q, want %q", got, want)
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
	if got, want := rr.Header().Get("Content-Type"), "application/json"; got != want {
		t.Fatalf("login Content-Type = %q, want %q", got, want)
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
	engine := gin.New()
	engine.GET("/v1/me", httpapi.RequireUser(tokens), func(c *gin.Context) {
		value, ok := c.Get("user_id")
		if !ok {
			t.Fatal("Gin context did not contain user_id")
		}
		ginUserID, ok := value.(uint64)
		if !ok || ginUserID != 42 {
			t.Fatalf("Gin user ID = %#v, want uint64(42)", value)
		}
		var contextOK bool
		receivedUserID, contextOK = auth.UserIDFromContext(c.Request.Context())
		if !contextOK {
			t.Fatal("UserIDFromContext() did not return a principal")
		}
		c.Status(http.StatusNoContent)
	})
	req := newJSONRequest("GET", "/v1/me", "")
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()

	engine.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("protected status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if receivedUserID != 42 {
		t.Fatalf("context user ID = %d, want 42", receivedUserID)
	}
}

func newRouter(t *testing.T) (*gin.Engine, *auth.Service) {
	t.Helper()
	users := &memoryUsers{}
	tokens := auth.NewTokenManager("test-signing-key", time.Hour)
	service := auth.NewService(users, tokens)
	return httpapi.NewRouter(service, tokens, func(c *gin.Context) {
		if _, ok := auth.UserIDFromContext(c.Request.Context()); !ok {
			c.String(http.StatusInternalServerError, "principal missing")
			return
		}
		c.Status(http.StatusNoContent)
	}), service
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
