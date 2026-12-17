## Task 3: Implement authentication and HTTP error conventions

**Files:**
- Create: `internal/auth/password.go`, `internal/auth/jwt.go`, `internal/auth/service.go`
- Create: `internal/transport/httpapi/router.go`, `internal/transport/httpapi/auth_handler.go`, `internal/transport/httpapi/errors.go`
- Create: `internal/repository/mysql/user.go`
- Test: `internal/auth/service_test.go`, `internal/transport/httpapi/auth_handler_test.go`

**Interfaces:**
- Produces `auth.Service.Register(ctx, email, password, displayName) (User, error)` and `auth.Service.Login(ctx, email, password) (string, error)`.
- Produces authenticated HTTP principal `auth.UserIDFromContext(ctx) (uint64, bool)`.

- [ ] **Step 1: Write HTTP tests for registration, login, and unauthenticated rejection.**

```go
func TestLoginReturnsBearerToken(t *testing.T) {
    rr := httptest.NewRecorder()
    router.ServeHTTP(rr, newJSONRequest("POST", "/v1/auth/login", `{"email":"a@b.test","password":"correct horse"}`))
    require.Equal(t, http.StatusOK, rr.Code)
    require.NotEmpty(t, responseToken(rr.Body.Bytes()))
}
```

- [ ] **Step 2: Run the auth tests and verify they fail.**

Run: `go test ./internal/auth ./internal/transport/httpapi -run 'Test(Login|Register)' -v`  
Expected: FAIL because handlers and services do not exist.

- [ ] **Step 3: Implement password hashing, JWT middleware, and stable error JSON.**

Use bcrypt for password hashes. Return errors as `{"code":"invalid_credentials","message":"invalid email or password"}`; never expose SQL or JWT parser errors. Add a `RequireUser` middleware to the router and store only the numeric user ID in request Context.

- [ ] **Step 4: Run unit tests and static checks.**

Run: `go test ./internal/auth ./internal/transport/httpapi -v; go vet ./...`  
Expected: PASS with no vet diagnostics.

- [ ] **Step 5: Commit authentication.**

```bash
git add internal/auth internal/transport/httpapi internal/repository/mysql/user.go
git commit -m "feat: add user authentication API"
```

