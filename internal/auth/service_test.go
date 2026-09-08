package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRegisterHashesPasswordAndLoginIssuesToken(t *testing.T) {
	users := &memoryUsers{}
	tokens := NewTokenManager("test-signing-key", time.Hour)
	service := NewService(users, tokens)

	registered, err := service.Register(context.Background(), "a@b.test", "correct horse", "Alice")
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if registered.ID == 0 {
		t.Fatal("Register() returned a zero user ID")
	}
	if users.passwordHash == "correct horse" || users.passwordHash == "" {
		t.Fatal("Register() did not store a password hash")
	}

	token, err := service.Login(context.Background(), "a@b.test", "correct horse")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	userID, err := tokens.Verify(token)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if userID != registered.ID {
		t.Fatalf("token user ID = %d, want %d", userID, registered.ID)
	}
}

func TestLoginDoesNotRevealWhetherCredentialsAreInvalid(t *testing.T) {
	users := &memoryUsers{user: User{ID: 1, Email: "a@b.test", PasswordHash: mustHash(t, "correct horse")}}
	service := NewService(users, NewTokenManager("test-signing-key", time.Hour))

	_, err := service.Login(context.Background(), "a@b.test", "wrong password")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() error = %v, want ErrInvalidCredentials", err)
	}

	_, err = service.Login(context.Background(), "missing@b.test", "wrong password")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() missing user error = %v, want ErrInvalidCredentials", err)
	}
}

func TestRegisterDoesNotExposeStoreErrors(t *testing.T) {
	users := &memoryUsers{createErr: errors.New("database password leaked")}
	service := NewService(users, NewTokenManager("test-signing-key", time.Hour))

	_, err := service.Register(context.Background(), "a@b.test", "correct horse", "Alice")

	if !errors.Is(err, ErrRegistrationFailed) {
		t.Fatalf("Register() error = %v, want ErrRegistrationFailed", err)
	}
}

func mustHash(t *testing.T, password string) string {
	t.Helper()
	hash, err := hashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	return hash
}

type memoryUsers struct {
	user         User
	passwordHash string
	createErr    error
}

func (m *memoryUsers) Create(_ context.Context, email, passwordHash, displayName string) (User, error) {
	if m.createErr != nil {
		return User{}, m.createErr
	}
	if m.user.ID != 0 {
		return User{}, ErrEmailAlreadyRegistered
	}
	m.passwordHash = passwordHash
	m.user = User{ID: 1, Email: email, PasswordHash: passwordHash, DisplayName: displayName}
	return m.user, nil
}

func (m *memoryUsers) FindByEmail(_ context.Context, email string) (User, error) {
	if m.user.ID == 0 || m.user.Email != email {
		return User{}, ErrUserNotFound
	}
	return m.user, nil
}
