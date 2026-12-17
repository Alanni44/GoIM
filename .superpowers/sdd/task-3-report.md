# Task 3: Authentication and HTTP error conventions

## Delivered

- Added `internal/auth` with bcrypt password hashing, a compact HS256 JWT issuer/verifier, numeric user-ID context helpers, and registration/login service methods.
- Added `internal/repository/mysql/user.go`, using `database/sql` only. It persists users in the existing `users.username` column, maps duplicate usernames to `auth.ErrEmailAlreadyRegistered`, and returns non-sensitive errors for other storage failures.
- Added HTTP registration and login routes:
  - `POST /v1/auth/register` returns `201` and a public user projection.
  - `POST /v1/auth/login` returns `200` and `{ "token": "..." }`.
  - `GET /v1/me` demonstrates the protected-route registration point; callers can pass their protected handler to `httpapi.NewRouter`.
- Added `httpapi.RequireUser`, which accepts only valid `Bearer` JWTs and places a `uint64` principal in request context. `auth.UserIDFromContext` retrieves it without storing a token or other credentials in context.
- Added stable JSON error responses. Invalid login credentials always return `401` with `{"code":"invalid_credentials","message":"invalid email or password"}`. Missing or invalid Bearer credentials return the distinct stable unauthenticated response. Internal repository errors are not propagated through the service or HTTP responses.

## Tests and TDD evidence

The initial focused test run was made before implementation and failed because the `auth` and `httpapi` packages and contracts did not exist. After implementation, tests cover:

- password hashing during registration and a token issued during successful login;
- identical invalid-credential behavior for an incorrect password and unknown user;
- suppression of a simulated storage error from registration;
- registration response projection, token response, stable login error JSON;
- missing-Bearer rejection and propagation of the numeric principal for a valid Bearer token.

Final verification (2026-09-08):

```text
go test ./...   # PASS
go vet ./...    # PASS, no diagnostics
git diff --check # PASS
```

The MySQL sequence integration test remains environment-gated and was skipped/passed according to the existing test configuration when no dedicated `GOIM_TEST_MYSQL_DSN` is supplied.

## Scope notes

- Added `golang.org/x/crypto` solely for bcrypt; no ORM or JWT parser dependency was introduced.
- The existing API command is still a health server and lacks database/JWT configuration. This task supplies the reusable router and dependencies; command-level dependency wiring needs configuration work outside Task 3's stated file list.

## P1 follow-up: constant-work missing-user login (2026-09-08)

- Corrected `auth.Service.Login` so any user lookup failure performs exactly one password comparison against a fixed, valid bcrypt dummy hash before returning `ErrInvalidCredentials`.
- Added a small password-comparer seam used by production with bcrypt and by the focused regression test with a recording fake. The test proves that a missing user invokes the comparison once with the dummy hash and submitted password; it intentionally makes no timing assertion.
- Existing invalid-credential and HTTP JSON behavior is unchanged, and storage/JWT errors remain redacted.

Verification:

```text
go test ./internal/auth ./internal/transport/httpapi -v  # PASS
go test ./...                                           # PASS
go vet ./...                                            # PASS, no diagnostics
git diff --check                                        # PASS
```
