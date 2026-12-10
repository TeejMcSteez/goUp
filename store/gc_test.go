package store_test

import (
	"database/sql"
	"goUp/config"
	"goUp/store"
	"goUp/types"
	"os"
	"path/filepath"
	"testing"
)

// These tests guard the contract main.go relies on: every config change,
// whether it comes from a handler (store.Update) or the hot reloader
// (store.Reload), runs the store's subscribers, so the DbSyncServices
// subscriber alone keeps the database in step without mutators or handlers
// touching it.

// setupGCStore builds a store and DB in a temp dir with services Alpha and
// Beta, seeds one row for each, and registers a sync subscriber identical to
// the one in main.go. The returned counter records how often it ran.
func setupGCStore(t *testing.T) (*config.ConfigStore, *sql.DB, *int) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "services.yml")
	dbPath := filepath.Join(dir, "gc.db")

	writeYML(t, cfgPath, "db_path: "+dbPath+`
services:
  Alpha:
    url: http://alpha.invalid
  Beta:
    url: http://beta.invalid
`)

	cfgStore := config.NewConfigStore(cfgPath)
	if err := cfgStore.LoadFromFile(); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	db, err := store.InitDB(cfgStore.Get())
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("db.Close: %v", err)
		}
	})

	for _, name := range []string{"Alpha", "Beta"} {
		if err := store.InsertData(db, types.ServiceData{ServiceName: name, ServiceHTTPResponse: "200"}); err != nil {
			t.Fatalf("InsertData %s: %v", name, err)
		}
	}

	runs := 0
	// mirrors the GC subscriber registered in main.go
	cfgStore.Subscribe(func(old, new *config.Config) {
		runs++
		store.DbSyncServices(db, old, new)
	})
	return cfgStore, db, &runs
}

func writeYML(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func rowCount(t *testing.T, db *sql.DB, name string) int {
	t.Helper()
	rows, err := store.GetDataForService(db, name)
	if err != nil {
		t.Fatalf("GetDataForService %s: %v", name, err)
	}
	return len(rows)
}

// Handlers mutate config through store.Update; removing a service there must
// drop its rows via the subscriber.
func TestStoreUpdateTriggersGC(t *testing.T) {
	cfgStore, db, runs := setupGCStore(t)

	if err := cfgStore.Update(func(c *config.Config) error {
		delete(c.Services, "Beta")
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if *runs != 1 {
		t.Fatalf("GC subscriber ran %d times, want 1", *runs)
	}
	if n := rowCount(t, db, "Beta"); n != 0 {
		t.Errorf("Beta rows after removal = %d, want 0", n)
	}
	if n := rowCount(t, db, "Alpha"); n != 1 {
		t.Errorf("Alpha rows = %d, want 1 (kept service must not be collected)", n)
	}
}

// The hot reloader calls store.Reload after an external edit; that path must
// run the GC subscriber too.
func TestStoreReloadTriggersGC(t *testing.T) {
	cfgStore, db, runs := setupGCStore(t)

	writeYML(t, cfgStore.Path(), "db_path: "+*cfgStore.Get().Database_Location+`
services:
  Beta:
    url: http://beta.invalid
`)
	changed, err := cfgStore.Reload()
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if !changed {
		t.Fatal("Reload reported no change after external edit")
	}

	if *runs != 1 {
		t.Fatalf("GC subscriber ran %d times, want 1", *runs)
	}
	if n := rowCount(t, db, "Alpha"); n != 0 {
		t.Errorf("Alpha rows after external removal = %d, want 0", n)
	}
	if n := rowCount(t, db, "Beta"); n != 1 {
		t.Errorf("Beta rows = %d, want 1", n)
	}
}

// Reload skips the store's own writes, so it must not run GC a second time
// for a change Update already handled.
func TestStoreReloadSkipsOwnWriteNoDoubleGC(t *testing.T) {
	cfgStore, _, runs := setupGCStore(t)

	if err := cfgStore.Update(func(c *config.Config) error {
		delete(c.Services, "Beta")
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	changed, err := cfgStore.Reload()
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if changed {
		t.Error("Reload treated the store's own write as an external change")
	}
	if *runs != 1 {
		t.Errorf("GC subscriber ran %d times, want 1", *runs)
	}
}

// A rename (configServicePut) only edits config; the subscriber must detect
// it (same URL, new name) and move the rows rather than delete them.
func TestStoreRenameSurvivesGC(t *testing.T) {
	cfgStore, db, _ := setupGCStore(t)

	if err := cfgStore.Update(func(c *config.Config) error {
		renamed := c.Services["Beta"]
		renamed.Name = "Gamma"
		_, err := config.UpdateConfigService(c, "Beta", renamed)
		return err
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if n := rowCount(t, db, "Gamma"); n != 1 {
		t.Errorf("Gamma rows after rename = %d, want 1 (GC must not drop renamed rows)", n)
	}
	if n := rowCount(t, db, "Beta"); n != 0 {
		t.Errorf("Beta rows after rename = %d, want 0", n)
	}
}

// Renaming a service by editing the file (same URL, new key) must carry its
// rows over to the new name via the Reload path.
func TestStoreReloadRenameKeepsRows(t *testing.T) {
	cfgStore, db, _ := setupGCStore(t)

	writeYML(t, cfgStore.Path(), "db_path: "+*cfgStore.Get().Database_Location+`
services:
  Alpha:
    url: http://alpha.invalid
  Gamma:
    url: http://beta.invalid
`)
	if _, err := cfgStore.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	if n := rowCount(t, db, "Gamma"); n != 1 {
		t.Errorf("Gamma rows after file rename = %d, want 1", n)
	}
	if n := rowCount(t, db, "Beta"); n != 0 {
		t.Errorf("Beta rows after file rename = %d, want 0", n)
	}
}

// An API rename that also changes the URL can't be matched by URL; the
// Renames hint set by UpdateConfigService must still carry the rows over.
func TestStoreRenameWithURLChangeKeepsRows(t *testing.T) {
	cfgStore, db, _ := setupGCStore(t)

	if err := cfgStore.Update(func(c *config.Config) error {
		_, err := config.UpdateConfigService(c, "Beta", config.Service{Name: "Gamma", URL: "http://gamma.invalid"})
		return err
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if n := rowCount(t, db, "Gamma"); n != 1 {
		t.Errorf("Gamma rows after rename+URL change = %d, want 1", n)
	}
	if n := rowCount(t, db, "Beta"); n != 0 {
		t.Errorf("Beta rows after rename+URL change = %d, want 0", n)
	}
}

// The Renames hint is per-change: the next Update's clone must start empty
// so an old rename is never replayed against an unrelated change.
func TestRenamesHintNotCarriedIntoNextUpdate(t *testing.T) {
	cfgStore, _, _ := setupGCStore(t)

	if err := cfgStore.Update(func(c *config.Config) error {
		_, err := config.UpdateConfigService(c, "Beta", config.Service{Name: "Gamma", URL: "http://beta.invalid"})
		return err
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if err := cfgStore.Update(func(c *config.Config) error {
		if len(c.Renames) != 0 {
			t.Errorf("Renames leaked into next Update: %v", c.Renames)
		}
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
}
