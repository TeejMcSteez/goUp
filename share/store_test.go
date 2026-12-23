package share_test

import (
	"context"
	"goUp/share"
	"path/filepath"
	"testing"
)

func TestStore_CreateListRevoke(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "share.db")
	s, err := share.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	l, err := s.Create(ctx, "  family  ")
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "family" || len(l.Token) < 40 || l.Created == "" {
		t.Fatalf("unexpected link %+v", l)
	}
	if def, _ := s.Create(ctx, ""); def.Name == "" {
		t.Fatal("empty name should get a default")
	}
	if !s.Valid(ctx, l.Token) {
		t.Fatal("new token should be valid")
	}
	for _, bad := range []string{"", "nope", l.Token[:10]} {
		if s.Valid(ctx, bad) {
			t.Fatalf("token %q should be invalid", bad)
		}
	}
	links, err := s.List(ctx)
	if err != nil || len(links) != 2 {
		t.Fatalf("want 2 links, got %v %v", links, err)
	}

	// Links survive a restart.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = share.Open(path); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if !s.Valid(ctx, l.Token) {
		t.Fatal("token should survive reopening")
	}

	// Revoke deletes the row.
	if got, err := s.Revoke(ctx, l.Token); err != nil || got.Name != "family" {
		t.Fatalf("revoke: %+v %v", got, err)
	}
	if s.Valid(ctx, l.Token) {
		t.Fatal("revoked token should be invalid")
	}
	if links, _ := s.List(ctx); len(links) != 1 {
		t.Fatalf("revoked row should be deleted, have %d links", len(links))
	}
	if _, err := s.Revoke(ctx, l.Token); err != share.ErrNotFound {
		t.Fatalf("second revoke: want ErrNotFound, got %v", err)
	}
}
