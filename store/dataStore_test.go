package store_test

import (
	"database/sql"
	"fmt"
	"goUp/config"
	"goUp/store"
	"goUp/types"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	code := m.Run()
	if err := os.Remove("store.test"); err != nil {
		fmt.Printf("Failed to remove test database file: %v", err)
	}
	os.Exit(code)
}

func setupTestDB(t *testing.T) (*sql.DB, func()) {
	db, _, cleanup := setupTestDBConfig(t)
	return db, cleanup
}

// setupTestDBConfig is setupTestDB that also returns the config the DB was
// opened with, for tests that pass it to config-aware helpers.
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

func TestInitDBNoConfig(t *testing.T) {
	_, err := store.InitDB(nil)
	if err == nil {
		t.Error("Expected error when initializing DB with nil config, but got nil")
	}
}

func TestInitDBNoDBLocation(t *testing.T) {
	_, err := store.InitDB(&config.Config{})
	if err == nil {
		t.Error("Expected error when initializing DB with no db_path in config, but got nil")
	}
}

func TestInsertAndGetData(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	testData := []types.ServiceData{
		{ServiceName: "service1", ServiceHTTPResponse: "200", Error: false},
		{ServiceName: "service2", ServiceHTTPResponse: "500", Error: true},
	}

	for _, sd := range testData {
		err := store.InsertData(db, sd)
		if err != nil {
			t.Fatalf("Failed to insert data: %v", err)
		}
	}

	retrievedData, err := store.GetData(db)
	if err != nil {
		t.Fatalf("Failed to get data: %v", err)
	}

	if len(retrievedData) != len(testData) {
		t.Errorf("Expected %d rows, got %d", len(testData), len(retrievedData))
	}

	// This assumes order is preserved, which is true for this simple case.
	for i, sd := range retrievedData {
		if sd.ServiceName != testData[i].ServiceName || sd.ServiceHTTPResponse != testData[i].ServiceHTTPResponse || sd.Error != testData[i].Error {
			t.Errorf("Mismatch in retrieved data. Expected %+v, got %+v", testData[i], sd)
		}
	}
}

func TestGetDataForService(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	testData := []types.ServiceData{
		{ServiceName: "service1", ServiceHTTPResponse: "200", Error: false},
		{ServiceName: "service2", ServiceHTTPResponse: "500", Error: true},
		{ServiceName: "service1", ServiceHTTPResponse: "201", Error: false},
	}

	for _, sd := range testData {
		err := store.InsertData(db, sd)
		if err != nil {
			t.Fatalf("Failed to insert data: %v", err)
		}
	}

	retrievedData, err := store.GetDataForService(db, "service1")
	if err != nil {
		t.Fatalf("Failed to get data for service: %v", err)
	}

	if len(retrievedData) != 2 {
		t.Errorf("Expected 2 rows for service1, got %d", len(retrievedData))
	}

	for _, sd := range retrievedData {
		if sd.ServiceName != "service1" {
			t.Errorf("Expected serviceName to be 'service1', got '%s'", sd.ServiceName)
		}
	}
}

func TestGetRecentData(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	allTestData := []types.ServiceData{
		{ServiceName: "service1", ServiceHTTPResponse: "200"},
		{ServiceName: "service2", ServiceHTTPResponse: "200"},
		{ServiceName: "service1", ServiceHTTPResponse: "500"},
		{ServiceName: "service2", ServiceHTTPResponse: "503"},
	}

	for _, sd := range allTestData {
		err := store.InsertData(db, sd)
		if err != nil {
			t.Fatalf("Failed to insert data: %v", err)
		}
	}

	recentData, err := store.GetRecentData(db, nil)
	if err != nil {
		t.Fatalf("Failed to get recent data: %v", err)
	}

	// two services inserted -> latest row per service
	const numOfServices = 2
	if len(recentData) != numOfServices {
		t.Errorf("Expected %d recent data points, got %d", numOfServices, len(recentData))
	}

	// It should return the last two inserted records in descending order of ID.
	if recentData[0].ServiceName != "service2" || recentData[0].ServiceHTTPResponse != "503" {
		t.Errorf("Unexpected recent data[0]: %+v, expected service2 with 503", recentData[0])
	}
	if recentData[1].ServiceName != "service1" || recentData[1].ServiceHTTPResponse != "500" {
		t.Errorf("Unexpected recent data[1]: %+v, expected service1 with 500", recentData[1])
	}
}

func TestGetResponseTimes(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	testData := []struct {
		types.ServiceData
		want string
	}{
		{types.ServiceData{ServiceName: "alpha", ServiceURL: "https://alpha.com", ServiceHTTPResponse: "200", ServiceResponseTime: (12 * time.Millisecond).Nanoseconds()}, "12ms"},
		{types.ServiceData{ServiceName: "beta", ServiceURL: "https://beta.com", ServiceHTTPResponse: "503", ServiceResponseTime: (340 * time.Millisecond).Nanoseconds()}, "340ms"},
	}
	for _, sd := range testData {
		if err := store.InsertData(db, sd.ServiceData); err != nil {
			t.Fatalf("InsertData failed: %v", err)
		}
	}

	results, err := store.GetResponseTimes(db)
	if err != nil {
		t.Fatalf("GetResponseTimes failed: %v", err)
	}
	if len(results) != len(testData) {
		t.Fatalf("Expected %d results, got %d", len(testData), len(results))
	}

	index := map[string]types.ServiceResponseTime{}
	for _, r := range results {
		index[r.Svc.ServiceName] = r
	}

	for _, td := range testData {
		r, ok := index[td.ServiceName]
		if !ok {
			t.Errorf("Missing entry for service %q", td.ServiceName)
			continue
		}
		if r.ResponseTime != td.want {
			t.Errorf("service %q: ResponseTime = %q, want %q (not the HTTP status %q)",
				td.ServiceName, r.ResponseTime, td.want, td.ServiceHTTPResponse)
		}
		if r.Svc.ServiceURL != td.ServiceURL {
			t.Errorf("service %q: URL = %q, want %q", td.ServiceName, r.Svc.ServiceURL, td.ServiceURL)
		}
	}
}

func TestClearDatabaseVacuums(t *testing.T) {
	db, cfg, cleanup := setupTestDBConfig(t)
	defer cleanup()

	// Insert enough data to grow beyond the initial schema pages
	payload := strings.Repeat("x", 1000)
	for i := range 500 {
		sd := types.ServiceData{
			ServiceName:         fmt.Sprintf("service%d", i),
			ServiceHTTPResponse: "500",
			ServiceAPIResponse:  payload,
			Error:               true,
		}
		if err := store.InsertData(db, sd); err != nil {
			t.Fatalf("Failed to insert data: %v", err)
		}
	}

	sizeBeforeClear, err := store.GetDatabaseSize(cfg)
	if err != nil {
		t.Fatalf("Failed to get database size: %v", err)
	}

	if err := store.ClearDatabase(db); err != nil {
		t.Fatalf("ClearDatabase failed: %v", err)
	}

	sizeAfterClear, err := store.GetDatabaseSize(cfg)
	if err != nil {
		t.Fatalf("Failed to get database size: %v", err)
	}

	if sizeAfterClear >= sizeBeforeClear {
		t.Errorf("Expected file to shrink after ClearDatabase: before=%d bytes after=%d bytes", sizeBeforeClear, sizeAfterClear)
	}
}
