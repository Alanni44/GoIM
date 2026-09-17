package auth

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrInvalidCredentials     = errors.New("invalid credentials")
	ErrEmailAlreadyRegistered = errors.New("email already registered")
	ErrInvalidRegistration    = errors.New("invalid registration")
	ErrRegistrationFailed     = errors.New("registration failed")
	ErrUserNotFound           = errors.New("user not found")
)

type User struct {
	ID           uint64
	Email        string
	PasswordHash string
	DisplayName  string
}

type UserStore interface {
	Create(ctx context.Context, email, passwordHash, displayName string) (User, error)
	FindByEmail(ctx context.Context, email string) (User, error)
}

type Service struct {
	users     UserStore
	tokens    *TokenManager
	passwords passwordComparer
}

func NewService(users UserStore, tokens *TokenManager) *Service {
	return newService(users, tokens, bcryptPasswordComparer{})
}

func newService(users UserStore, tokens *TokenManager, passwords passwordComparer) *Service {
	return &Service{users: users, tokens: tokens, passwords: passwords}
}

func (s *Service) Register(ctx context.Context, email, password, displayName string) (User, error) {
	email = strings.TrimSpace(email)
	displayName = strings.TrimSpace(displayName)
	if email == "" || password == "" || displayName == "" {
		return User{}, ErrInvalidRegistration
	}
	hash, err := hashPassword(password)
	if err != nil {
		return User{}, ErrInvalidRegistration
	}
	user, err := s.users.Create(ctx, email, hash, displayName)
	if err != nil {
		if errors.Is(err, ErrEmailAlreadyRegistered) {
			return User{}, ErrEmailAlreadyRegistered
		}
		return User{}, ErrRegistrationFailed
	}
	user.PasswordHash = ""
	return user, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (string, error) {
	user, err := s.users.FindByEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		_ = s.passwords.Matches(dummyPasswordHash, password)
		return "", ErrInvalidCredentials
	}
	if !s.passwords.Matches(user.PasswordHash, password) {
		return "", ErrInvalidCredentials
	}
	token, err := s.tokens.Issue(user.ID)
	if err != nil {
		return "", ErrInvalidCredentials
	}
	return token, nil
}
