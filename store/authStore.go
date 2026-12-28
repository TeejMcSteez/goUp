package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	database "goUp/internal/db"
	"log/slog"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// ErrInvalidReferral covers unknown, expired and already used referrals, so
// callers can't tell which of those a rejected token was.
var ErrInvalidReferral = errors.New("referral link is invalid, expired or already used")

// ReferralTTL is how long a referral link can be used for.
const ReferralTTL = 24 * time.Hour

// ReferralLink returns the sign-up URL for token. It's carried in the URL
// fragment, which browsers don't send, keeping it out of access logs and
// Referer headers.
func ReferralLink(origin, token string) string {
	return strings.TrimRight(origin, "/") + "/signup#token=" + token
}

// User is an account that signs in with a passkey. Implements webauthn.User.
type User struct {
	ID          int64 // 0 until saved by RegisterUser
	Handle      []byte
	Name        string
	Credentials []webauthn.Credential
}

func (u *User) WebAuthnID() []byte                         { return u.Handle }
func (u *User) WebAuthnName() string                       { return u.Name }
func (u *User) WebAuthnDisplayName() string                { return u.Name }
func (u *User) WebAuthnCredentials() []webauthn.Credential { return u.Credentials }

// NewUser returns an unsaved user with a random WebAuthn handle.
func NewUser(name string) *User {
	handle := make([]byte, 64)
	_, _ = rand.Read(handle)
	return &User{Handle: handle, Name: name}
}

func CountUsers(ctx context.Context, db *sql.DB) (int64, error) {
	return database.New(db).CountUsers(ctx)
}

// LoadUserByHandle returns the user and all of their credentials.
func LoadUserByHandle(ctx context.Context, db *sql.DB, handle []byte) (*User, error) {
	q := database.New(db)
	row, err := q.GetUserByHandle(ctx, handle)
	if err != nil {
		return nil, fmt.Errorf("failed to load user: %w", err)
	}
	creds, err := q.GetUserCredentials(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to load user credentials: %w", err)
	}
	user := &User{ID: row.ID, Handle: row.Handle, Name: row.Name}
	for _, c := range creds {
		var cred webauthn.Credential
		if err := json.Unmarshal([]byte(c.Data), &cred); err != nil {
			return nil, fmt.Errorf("failed to decode user credential: %w", err)
		}
		user.Credentials = append(user.Credentials, cred)
	}
	return user, nil
}

// UpdateCredential saves the state (sign count, flags) a login changes.
func UpdateCredential(ctx context.Context, db *sql.DB, cred *webauthn.Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	return database.New(db).UpdateCredential(ctx, database.UpdateCredentialParams{Data: string(data), ID: cred.ID})
}

// CreateReferral stores a new single use referral and returns its token. Only
// the hash is stored, so the token can't be recovered later. createdBy is nil
// for bootstrap and recovery (cmd/recover) referrals, where a new one replaces
// any earlier unused one.
func CreateReferral(ctx context.Context, db *sql.DB, createdBy *int64, ttl time.Duration) (string, error) {
	q := database.New(db)
	creator := sql.NullInt64{}
	if createdBy != nil {
		creator = sql.NullInt64{Int64: *createdBy, Valid: true}
	} else if err := q.DeleteBootstrapReferrals(ctx); err != nil {
		return "", err
	}
	token := rand.Text()
	now := time.Now()
	if err := q.InsertReferral(ctx, database.InsertReferralParams{
		TokenHash: hashToken(token),
		CreatedBy: creator,
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
	}); err != nil {
		return "", err
	}
	return token, nil
}

// CheckReferral returns ErrInvalidReferral if token can't be used. It does not
// consume it, RegisterUser does.
func CheckReferral(ctx context.Context, db *sql.DB, token string) error {
	n, err := database.New(db).CountUsableReferral(ctx, database.CountUsableReferralParams{
		TokenHash: hashToken(token),
		Now:       time.Now().Unix(),
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrInvalidReferral
	}
	return nil
}

// RegisterUser consumes the referral and saves the user with their first
// credential in one transaction: a referral creates at most one user, and a
// failed registration leaves it usable. Sets user.ID on success.
func RegisterUser(ctx context.Context, db *sql.DB, token string, user *User, cred *webauthn.Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			slog.Error("failed to roll back user registration", "ERROR", err)
		}
	}()
	q := database.New(tx)
	now := time.Now().Unix()

	used, err := q.ConsumeReferral(ctx, database.ConsumeReferralParams{
		Now:       sql.NullInt64{Int64: now, Valid: true},
		TokenHash: hashToken(token),
	})
	if err != nil {
		return err
	}
	if used == 0 {
		return ErrInvalidReferral
	}
	id, err := q.InsertUser(ctx, database.InsertUserParams{Handle: user.Handle, Name: user.Name, CreatedAt: now})
	if err != nil {
		return err
	}
	if err := q.InsertCredential(ctx, database.InsertCredentialParams{ID: cred.ID, UserID: id, Data: string(data)}); err != nil {
		return err
	}
	// part of the transaction, so a used referral is never left behind
	if err := q.DeleteExpiredOrConsumedReferrals(ctx, database.DeleteExpiredOrConsumedReferralsParams{
		Now:       now,
		TokenHash: hashToken(token),
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	user.ID = id
	user.Credentials = append(user.Credentials, *cred)
	return nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// DeleteExpiredReferrals removes referrals that expired without being used,
// RegisterUser removes the used ones.
func DeleteExpiredReferrals(ctx context.Context, db *sql.DB) error {
	return database.New(db).DeleteExpiredReferrals(ctx, time.Now().Unix())
}
