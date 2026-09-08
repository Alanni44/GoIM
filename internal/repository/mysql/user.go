package mysql

import (
	"context"
	"database/sql"
	"errors"

	"github.com/go-sql-driver/mysql"
	"goim/internal/auth"
)

type UserRepository struct {
	db *sql.DB
}

func NewUserRepository(db *sql.DB) *UserRepository {
	return &UserRepository{db: db}
}

func (r *UserRepository) Create(ctx context.Context, email, passwordHash, displayName string) (auth.User, error) {
	result, err := r.db.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, display_name) VALUES (?, ?, ?)",
		email, passwordHash, displayName,
	)
	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			return auth.User{}, auth.ErrEmailAlreadyRegistered
		}
		return auth.User{}, errors.New("create user failed")
	}
	id, err := result.LastInsertId()
	if err != nil || id <= 0 {
		return auth.User{}, errors.New("create user failed")
	}
	return auth.User{ID: uint64(id), Email: email, PasswordHash: passwordHash, DisplayName: displayName}, nil
}

func (r *UserRepository) FindByEmail(ctx context.Context, email string) (auth.User, error) {
	var user auth.User
	err := r.db.QueryRowContext(ctx,
		"SELECT id, username, password_hash, display_name FROM users WHERE username = ?", email,
	).Scan(&user.ID, &user.Email, &user.PasswordHash, &user.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.User{}, auth.ErrUserNotFound
	}
	if err != nil {
		return auth.User{}, errors.New("find user failed")
	}
	return user, nil
}

var _ auth.UserStore = (*UserRepository)(nil)
