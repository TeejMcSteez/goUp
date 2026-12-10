package store_test

import (
	"goUp/config"
	"os"
	"testing"
)

// loadConfig reads path through a fresh ConfigStore, the same way main does.
func loadConfig(path string) (*config.Config, error) {
	s := config.NewConfigStore(path)
	if err := s.LoadFromFile(); err != nil {
		return nil, err
	}
	return s.Get(), nil
}

// createTestYML writes content to ./services.yml and returns a cleanup func.
func createTestYML(content string, t *testing.T) func() {
	if err := os.WriteFile("services.yml", []byte(content), 0644); err != nil {
		t.Fatalf("Failed to create test services.yml: %v", err)
	}
	return func() {
		if err := os.Remove("services.yml"); err != nil {
			t.Errorf("Failed to remove test config file: %v", err)
		}
	}
}
