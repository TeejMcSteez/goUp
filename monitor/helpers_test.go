package monitor_test

import (
	"database/sql"
	"goUp/config"
	"goUp/store"
	"os"
	"testing"
)

// setupTestDBConfig opens a fresh test database and returns it with the
// config it was opened with. Duplicated from store's test helpers so the
// monitor tests stay self-contained.
func setupTestDBConfig(t *testing.T) (*sql.DB, *config.Config, func()) {
	dbPath := "./test_db.db"
	cfg := &config.Config{
		Database_Location: &dbPath,
	}

	db, err := store.InitDB(cfg)
	if err != nil {
		t.Fatalf("Failed to initialize test database: %v", err)
	}

	cleanup := func() {
		if err := db.Close(); err != nil {
			t.Errorf("Failed to close the databse: %v", err)
		}
		if err := os.Remove(dbPath); err != nil {
			t.Errorf("failed to remove the database file: %v", err)
		}
	}

	return db, cfg, cleanup
}
