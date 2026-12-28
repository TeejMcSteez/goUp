package workers

import (
	"context"
	"goUp/config"
	"goUp/store"
	"path/filepath"
	"testing"
	"time"
)

func TestReferralPurger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.db")
	db, err := store.InitDB(&config.Config{Database_Location: &path})
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := store.CreateReferral(t.Context(), db, nil, -time.Second); err != nil {
		t.Fatalf("create referral: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		startReferralPurger(ctx, db, 10*time.Millisecond)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM referrals`).Scan(&n); err != nil {
			t.Fatalf("count referrals: %v", err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired referral was not purged")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("purger did not stop after context cancellation")
	}
}
