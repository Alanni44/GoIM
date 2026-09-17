package auth

import "golang.org/x/crypto/bcrypt"

const bcryptCost = bcrypt.DefaultCost

// dummyPasswordHash is a valid bcrypt hash used when a user lookup fails so
// that login failure paths still perform one bcrypt comparison.
const dummyPasswordHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

type passwordComparer interface {
	Matches(hash, password string) bool
}

type bcryptPasswordComparer struct{}

func (bcryptPasswordComparer) Matches(hash, password string) bool {
	return passwordMatches(hash, password)
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func passwordMatches(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
