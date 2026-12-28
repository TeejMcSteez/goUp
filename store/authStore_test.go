package store_test

import (
	"database/sql"
	"errors"
	"goUp/config"
	"goUp/store"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func openAuthDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := store.InitDB(&config.Config{Database_Location: &path})
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func createReferral(t *testing.T, db *sql.DB, createdBy *int64, ttl time.Duration) string {
	t.Helper()
	token, err := store.CreateReferral(t.Context(), db, createdBy, ttl)
	if err != nil {
		t.Fatalf("create referral: %v", err)
	}
	return token
}

func registerUser(t *testing.T, db *sql.DB, token, name string) (int64, error) {
	t.Helper()
	user := store.NewUser(name)
	err := store.RegisterUser(t.Context(), db, token, user, &webauthn.Credential{ID: []byte(name)})
	return user.ID, err
}

func wantReferrals(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(`SELECT COUNT(*) FROM referrals`).Scan(&got); err != nil {
		t.Fatalf("count referrals: %v", err)
	}
	if got != want {
		t.Errorf("got %d stored referrals, want %d", got, want)
	}
}

func TestRegisterUser_DeletesReferral(t *testing.T) {
	db := openAuthDB(t, filepath.Join(t.TempDir(), "auth.db"))
	token := createReferral(t, db, nil, time.Hour)

	id, err := registerUser(t, db, token, "first")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	wantReferrals(t, db, 0)
	if _, err := registerUser(t, db, token, "second"); !errors.Is(err, store.ErrInvalidReferral) {
		t.Errorf("reused referral: got %v, want ErrInvalidReferral", err)
	}

	// a failed registration (duplicate credential id) must leave it usable
	token = createReferral(t, db, &id, time.Hour)
	if _, err := registerUser(t, db, token, "first"); err == nil {
		t.Fatal("duplicate credential was accepted")
	}
	if err := store.CheckReferral(t.Context(), db, token); err != nil {
		t.Errorf("referral unusable after failed registration: %v", err)
	}
}

func TestDeleteExpiredReferrals(t *testing.T) {
	db := openAuthDB(t, filepath.Join(t.TempDir(), "auth.db"))
	id, err := registerUser(t, db, createReferral(t, db, nil, time.Hour), "user")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	valid := createReferral(t, db, &id, time.Hour)
	expired := createReferral(t, db, &id, -time.Second)

	if _, err := registerUser(t, db, expired, "late"); !errors.Is(err, store.ErrInvalidReferral) {
		t.Errorf("expired referral: got %v, want ErrInvalidReferral", err)
	}
	if err := store.DeleteExpiredReferrals(t.Context(), db); err != nil {
		t.Fatalf("delete expired: %v", err)
	}
	wantReferrals(t, db, 1)
	if err := store.CheckReferral(t.Context(), db, valid); err != nil {
		t.Errorf("valid referral was removed: %v", err)
	}
}

// The purge has to run on every start, not once per database like a migration.
func TestInitDB_PurgesReferralsEveryStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.db")
	db := openAuthDB(t, path)
	id, err := registerUser(t, db, createReferral(t, db, nil, time.Hour), "user")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	valid := createReferral(t, db, &id, time.Hour)

	for range 2 {
		createReferral(t, db, &id, -time.Second)
		// marked as used by a version that kept used referrals
		if _, err := db.Exec(`INSERT INTO referrals (token_hash, created_at, expires_at, used_at)
			VALUES ('used', 0, ?, 1)`, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatalf("insert used referral: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		db = openAuthDB(t, path)
		wantReferrals(t, db, 1)
		if err := store.CheckReferral(t.Context(), db, valid); err != nil {
			t.Errorf("valid referral was removed: %v", err)
		}
	}
}
