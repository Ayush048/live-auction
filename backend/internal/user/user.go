// Package user handles accounts and credentials.
//
// Like the other domain packages it returns sentinel errors and knows nothing about
// HTTP; httpapi maps those errors to status codes.
package user

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"

	"liveauction/internal/db/gen"
)

// bcryptCost is deliberately slow. Raising it costs login latency; lowering it costs
// security if the hashes ever leak.
const bcryptCost = 12

const (
	minPasswordLength = 8
	maxPasswordLength = 72 // bcrypt silently truncates beyond this
)

var (
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrInvalidEmail       = errors.New("invalid email address")
	ErrWeakPassword       = errors.New("password does not meet requirements")
	ErrDisplayNameInvalid = errors.New("display name is required")
)

// decoyHash is compared against when no account matches, so that a failed login takes
// the same time whether or not the email exists. Without it, response timing tells an
// attacker which addresses are registered.
//
// Computed once, lazily, so the cost is not paid at startup.
var decoyHash = sync.OnceValue(func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte("decoy-password-not-in-use"), bcryptCost)
	if err != nil {
		// GenerateFromPassword only fails on an invalid cost, which is a constant here.
		panic(fmt.Sprintf("generate decoy hash: %v", err))
	}
	return hash
})

// Service manages accounts.
type Service struct {
	queries *gen.Queries
}

// NewService builds a user service.
func NewService(queries *gen.Queries) *Service {
	return &Service{queries: queries}
}

// Register creates an account.
func (s *Service) Register(ctx context.Context, email, password, displayName string) (gen.User, error) {
	email = strings.TrimSpace(email)
	displayName = strings.TrimSpace(displayName)

	if _, err := mail.ParseAddress(email); err != nil {
		return gen.User{}, ErrInvalidEmail
	}
	if len(password) < minPasswordLength || len(password) > maxPasswordLength {
		return gen.User{}, ErrWeakPassword
	}
	if displayName == "" {
		return gen.User{}, ErrDisplayNameInvalid
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return gen.User{}, fmt.Errorf("hash password: %w", err)
	}

	created, err := s.queries.CreateUser(ctx, gen.CreateUserParams{
		Email:        email,
		PasswordHash: string(hash),
		DisplayName:  displayName,
	})
	if err != nil {
		// Detected by SQLSTATE rather than by matching the message text, which varies
		// between Postgres versions and locales.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return gen.User{}, ErrEmailTaken
		}
		return gen.User{}, fmt.Errorf("create user: %w", err)
	}
	return created, nil
}

// Authenticate verifies credentials.
//
// An unknown email and a wrong password both return ErrInvalidCredentials, and both run
// a bcrypt comparison, so the two cases are indistinguishable to a caller.
func (s *Service) Authenticate(ctx context.Context, email, password string) (gen.User, error) {
	found, err := s.queries.GetUserByEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = bcrypt.CompareHashAndPassword(decoyHash(), []byte(password))
			return gen.User{}, ErrInvalidCredentials
		}
		return gen.User{}, fmt.Errorf("look up user: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(found.PasswordHash), []byte(password)); err != nil {
		return gen.User{}, ErrInvalidCredentials
	}
	return found, nil
}

// ByID loads an account.
func (s *Service) ByID(ctx context.Context, id uuid.UUID) (gen.User, error) {
	found, err := s.queries.GetUserByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.User{}, ErrInvalidCredentials
		}
		return gen.User{}, fmt.Errorf("load user: %w", err)
	}
	return found, nil
}
