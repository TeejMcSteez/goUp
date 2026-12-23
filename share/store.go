// Package share stores read-only public share links (issue #125) in their
// own small SQLite database, separate from the monitoring data. The
// monitoring database can be cleared from the UI or deleted on shutdown when
// persist_db is off; share links shouldn't vanish with it. Revoking a link
// deletes its row, and every create and revoke is logged.
package share

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// tokenBytes is the entropy of a share token (256 bits).
const tokenBytes = 32

// ErrNotFound is returned when revoking a token that doesn't exist.
var ErrNotFound = errors.New("share link not found")

// Link is one read-only public link. Token is the secret part of the URL
// (/share/<token>/); Name is only a label for the owner.
type Link struct {
	Name    string `json:"name"`
	Token   string `json:"token"`
	Created string `json:"created"`
}

// Store is the share link database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS share_links (
	token_hash TEXT PRIMARY KEY,
	token      TEXT NOT NULL,
	name       TEXT NOT NULL,
	created_at TEXT NOT NULL
)`

// Open opens (creating if needed) the share link database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// hashToken is the lookup key. Lookups go by hash so the database's string
// comparison never runs on the secret itself.
func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// logID identifies a link in logs without revealing its token.
func logID(tok string) string { return hashToken(tok)[:12] }

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// List returns every link, newest first.
func (s *Store) List(ctx context.Context) ([]Link, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, token, created_at FROM share_links ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	links := []Link{}
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.Name, &l.Token, &l.Created); err != nil {
			return nil, err
		}
		links = append(links, l)
	}
	return links, rows.Err()
}

// Create makes a new link named name (a default label if empty).
func (s *Store) Create(ctx context.Context, name string) (Link, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Shared view"
	}
	tok, err := newToken()
	if err != nil {
		return Link{}, err
	}
	l := Link{Name: name, Token: tok, Created: time.Now().UTC().Format(time.RFC3339)}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO share_links (token_hash, token, name, created_at) VALUES (?, ?, ?, ?)`,
		hashToken(tok), tok, l.Name, l.Created); err != nil {
		return Link{}, err
	}
	slog.Info("share link created", "name", l.Name, "id", logID(tok))
	return l, nil
}

// Revoke deletes the link with token, so it stops working at once.
func (s *Store) Revoke(ctx context.Context, tok string) (Link, error) {
	var l Link
	err := s.db.QueryRowContext(ctx,
		`DELETE FROM share_links WHERE token_hash = ? RETURNING name, token, created_at`,
		hashToken(tok)).Scan(&l.Name, &l.Token, &l.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	if err != nil {
		return Link{}, err
	}
	slog.Info("share link revoked", "name", l.Name, "id", logID(tok))
	return l, nil
}

// Lookup returns the link for tok, or false if there is none. Errors count
// as no link, so a database problem fails closed.
func (s *Store) Lookup(ctx context.Context, tok string) (Link, bool) {
	if s == nil || tok == "" {
		return Link{}, false
	}
	var l Link
	err := s.db.QueryRowContext(ctx,
		`SELECT name, token, created_at FROM share_links WHERE token_hash = ?`,
		hashToken(tok)).Scan(&l.Name, &l.Token, &l.Created)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Error("share link lookup failed", "error", err)
		}
		return Link{}, false
	}
	return l, true
}

// Valid reports whether tok is a live share link.
func (s *Store) Valid(ctx context.Context, tok string) bool {
	_, ok := s.Lookup(ctx, tok)
	return ok
}

// LogID is the non-secret identifier used for a token in logs.
func LogID(tok string) string { return logID(tok) }
