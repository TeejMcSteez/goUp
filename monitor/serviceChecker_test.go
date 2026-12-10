package monitor_test

import (
	"database/sql"
	"goUp/config"
	"goUp/monitor"
	"goUp/store"
	"goUp/types"
	"testing"
	"time"
)

func TestServiceCheck(t *testing.T) {
	cfg := &config.Config{
		Services: map[string]config.Service{
			"test1": {
				Name:            "test1",
				URL:             "http://test1.com",
				Valid_Responses: &[]string{"200", "201"},
			},
			"test2": {
				Name:            "test2",
				URL:             "http://test2.com",
				Valid_Responses: &[]string{"200"},
			},
		},
	}

	sd := []types.ServiceData{
		{ServiceName: "test1", ServiceHTTPResponse: "200", ServiceAPIResponse: "", ServiceResponseTime: 0},
		{ServiceName: "test2", ServiceHTTPResponse: "303", ServiceAPIResponse: "", ServiceResponseTime: 0},
	}
	res, err := monitor.Check(cfg, sd)

	if err != nil {
		t.Errorf("Error checking data: %v", err)
	}

	if len(res) != 1 {
		t.Errorf("Expected 1 error, but got %d", len(res))
	}
}

func TestUptimeRounding(t *testing.T) {
	db, cfg, cleanup := setupTestDBConfig(t)
	defer cleanup()

	cfg.Services = map[string]config.Service{
		"roundService": {
			Name:            "roundService",
			URL:             "http://test.com",
			Valid_Responses: &[]string{"200"},
		},
	}

	// 1 down out of 3 = 0.3333... should round to 0.33
	testData := []types.ServiceData{
		{ServiceName: "roundService", ServiceHTTPResponse: "200"},
		{ServiceName: "roundService", ServiceHTTPResponse: "200"},
		{ServiceName: "roundService", ServiceHTTPResponse: "503"},
	}

	for _, sd := range testData {
		if err := store.InsertData(db, sd); err != nil {
			t.Fatalf("Failed to insert data: %v", err)
		}
	}

	avg, err := monitor.GetUptimeAverage(db, cfg, "roundService")
	if err != nil {
		t.Fatalf("Error getting uptime average: %v", err)
	}

	expected := 0.33
	if *avg != expected {
		t.Errorf("Expected average to be %.2f, but got %f", expected, *avg)
	}
}

func TestUptimeCalculation(t *testing.T) {
	db, cfg, cleanup := setupTestDBConfig(t)
	defer cleanup()

	cfg.Services = map[string]config.Service{
		"testService": {
			Name:            "testService",
			URL:             "http://test.com",
			Valid_Responses: &[]string{"200"},
		},
	}

	testData := []types.ServiceData{
		{ServiceName: "testService", ServiceHTTPResponse: "200"},
		{ServiceName: "testService", ServiceHTTPResponse: "200"},
		{ServiceName: "testService", ServiceHTTPResponse: "503"}, // down
		{ServiceName: "testService", ServiceHTTPResponse: "200"},
	}

	for _, sd := range testData {
		err := store.InsertData(db, sd)
		if err != nil {
			t.Fatalf("Failed to insert data: %v", err)
		}
	}

	avg, err := monitor.GetUptimeAverage(db, cfg, "testService")
	if err != nil {
		t.Fatalf("Error getting uptime average: %v", err)
	}

	expectedAvg := 0.25
	if *avg != expectedAvg {
		t.Errorf("Expected average to be %f, but got %f", expectedAvg, *avg)
	}
}

func TestGetPastUptimeFunctions(t *testing.T) {
	type uptimeFunc func(*sql.DB, *config.Config, string) (*float64, error)

	cases := []struct {
		name   string
		fn     uptimeFunc
		window time.Duration
	}{
		{"GetPastHourUptime", monitor.GetPastHourUptime, time.Hour},
		{"GetPast12HourUptime", monitor.GetPast12HourUptime, 12 * time.Hour},
		{"GetPastDayUptime", monitor.GetPastDayUptime, 24 * time.Hour},
		{"GetPastWeekUptime", monitor.GetPastWeekUptime, 168 * time.Hour},
		{"GetPastMonthUptime", monitor.GetPastMonthUptime, 730 * time.Hour},
		{"GetPastYearUptime", monitor.GetPastYearUptime, 8760 * time.Hour},
	}

	setupService := func(t *testing.T, serviceName string) (*sql.DB, *config.Config) {
		db, cfg, cleanup := setupTestDBConfig(t)
		t.Cleanup(cleanup)

		cfg.Services = map[string]config.Service{
			serviceName: {
				Name:            serviceName,
				URL:             "http://test.com",
				Valid_Responses: &[]string{"200"},
			},
		}
		return db, cfg
	}

	for _, tc := range cases {
		t.Run(tc.name+"/WithinWindow", func(t *testing.T) {
			serviceName := "svc_" + tc.name
			db, cfg := setupService(t, serviceName)

			now := time.Now()
			testData := []types.ServiceData{
				// Within the window: 1 down out of 3
				{ServiceName: serviceName, ServiceHTTPResponse: "200", Timestamp: now.Add(-tc.window / 2)},
				{ServiceName: serviceName, ServiceHTTPResponse: "200", Timestamp: now.Add(-tc.window / 4)},
				{ServiceName: serviceName, ServiceHTTPResponse: "503", Timestamp: now.Add(-time.Minute)},
				// Outside the window: should be excluded from the calculation
				{ServiceName: serviceName, ServiceHTTPResponse: "503", Timestamp: now.Add(-tc.window - time.Hour)},
			}

			for _, sd := range testData {
				if err := store.InsertData(db, sd); err != nil {
					t.Fatalf("Failed to insert data: %v", err)
				}
			}

			avg, err := tc.fn(db, cfg, serviceName)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if avg == nil {
				t.Fatal("Expected non-nil average, got nil")
			}

			expected := 0.33
			if avg != nil {
				if *avg != expected {
					t.Errorf("Expected average %.2f, but got %f", expected, *avg)
				}
			} else {
				t.Error("Average is nil")
			}
		})

		t.Run(tc.name+"/OutsideWindowOnly", func(t *testing.T) {
			serviceName := "svc_outside_" + tc.name
			db, cfg := setupService(t, serviceName)

			now := time.Now()
			sd := types.ServiceData{
				ServiceName:         serviceName,
				ServiceHTTPResponse: "503",
				Timestamp:           now.Add(-tc.window - time.Hour),
			}
			if err := store.InsertData(db, sd); err != nil {
				t.Fatalf("Failed to insert data: %v", err)
			}

			avg, err := tc.fn(db, cfg, serviceName)
			if err != nil {
				t.Errorf("Expected nil error, but got: %v", err)
			}
			if avg != nil {
				t.Errorf("Expected nil average when all data is outside the window, got %v", *avg)
			}
		})

		t.Run(tc.name+"/NoData", func(t *testing.T) {
			serviceName := "svc_empty_" + tc.name
			db, cfg := setupService(t, serviceName)

			avg, err := tc.fn(db, cfg, serviceName)
			if err != nil {
				t.Errorf("Expected nil error, but got: %v", err)
			}
			if avg != nil {
				t.Errorf("Expected nil average when there is no data, got %v", *avg)
			}
		})
	}
}
