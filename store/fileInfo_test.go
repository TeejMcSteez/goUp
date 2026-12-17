package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"goUp/store"
	"goUp/types"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Returns 500 new valid test items
func getTestServiceData() []types.ServiceData {
	svcData := []types.ServiceData{}
	for i := range 500 {
		svcData = append(svcData, types.ServiceData{
			ServiceName:         "example" + strconv.Itoa(i),
			ServiceHTTPResponse: "200",
			ServiceAPIResponse:  "",
			Timestamp:           time.Now(),
			Error:               false,
		})
	}
	return svcData
}

func TestGetDatabaseSize(t *testing.T) {
	ymlContent := `db_path: "./test_data.db"
services:
  service2:
    url: "https://example.com"
    retry: 2
  service3:
    url: "https://www.apple.com"
    retry: 2
`
	cleanup := createTestYML(ymlContent, t)
	defer cleanup()
	defer func() {
		if err := os.Remove("./test_data.db"); err != nil && !os.IsNotExist(err) {
			t.Errorf("Error removing test database file: %v", err)
		}
	}()

	cfg, err := loadConfig("services.yml")
	if err != nil {
		t.Fatalf("Failed to load configuration file: %v", err)
	}

	initialSize, err := store.GetDatabaseSize(cfg)
	if err != nil {
		t.Fatalf("Failed to get initial database size: %v", err)
	}

	db, err := store.InitDB(cfg)
	if err != nil {
		t.Fatalf("Failure to initialize database: %v", err)
	}

	testData := getTestServiceData()
	for i := range len(testData) {
		if err := store.InsertData(db, testData[i]); err != nil {
			t.Fatalf("Failed to insert test data into the database")
		}
	}

	newSize, err := store.GetDatabaseSize(cfg)
	if err != nil {
		t.Errorf("failed to get database size: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Failed to shutdown the database %v: ", err)
	}
	if err := store.CleanupDbFiles(cfg); err != nil {
		t.Fatalf("Error cleaning up the database: %v", err)
	}
	if newSize <= initialSize {
		t.Fatal("New size is smaller or same as the initital size")
	}

}

func TestGetFilestampSize(t *testing.T) {
	before := time.Now()
	testFileName := "timestamp_test.txt"
	tmpFile, err := os.CreateTemp("", testFileName)
	if err != nil {
		t.Fatalf("Failed to create temp file: %v", err)
	}
	defer func() {
		if err := os.Remove(tmpFile.Name()); err != nil {
			t.Errorf("Failed to remove the test file: %v", err)
		}
	}()
	if err := tmpFile.Close(); err != nil {
		t.Fatalf("Failed to close temp file: %v", err)
	}

	stamp, err := store.GetFileTimestamp(tmpFile.Name())
	if err != nil {
		t.Fatalf("GetFileStamp failed: %v", err)
	}
	after := time.Now()
	tolerance := 2 * time.Second
	if stamp.Before(before.Add(-tolerance)) || stamp.After(after.Add(tolerance)) {
		t.Fatal("Timestamp between start and file creation was 2 seconds +-")
	}
}

func TestHashMatchesContentAndDetectsChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hash_test.yml")

	first := []byte("services:\n  a:\n    url: https://a.example.com\n")
	if err := os.WriteFile(path, first, 0644); err != nil {
		t.Fatalf("write first content: %v", err)
	}
	h1, err := store.Hash(context.Background(), path)
	if err != nil {
		t.Fatalf("hash first content: %v", err)
	}
	if h1 != sha256.Sum256(first) {
		t.Fatal("hash does not match sha256 of the file contents")
	}

	second := []byte("services:\n  b:\n    url: https://b.example.com\n")
	if err := os.WriteFile(path, second, 0644); err != nil {
		t.Fatalf("write second content: %v", err)
	}
	h2, err := store.Hash(context.Background(), path)
	if err != nil {
		t.Fatalf("hash second content: %v", err)
	}
	if h1 == h2 {
		t.Fatal("hash did not change after the file contents changed")
	}
}

func TestHashCancelledContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hash_cancel.yml")
	if err := os.WriteFile(path, []byte("x"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := store.Hash(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestHashMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does_not_exist.yml")
	if _, err := store.Hash(context.Background(), missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}
