package workers_test

import (
	"context"
	"fmt"
	"goUp/config"
	"goUp/workers"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHotReloaderStopsOnContextCancel(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "hot_reloader_test_*.txt")
	if err != nil {
		t.Fatalf("Failed to create temp file: %v", err)
	}
	defer func() {
		if err := os.Remove(tmpFile.Name()); err != nil {
			t.Errorf("Failed to remove temp file: %v", err)
		}
	}()
	if err := tmpFile.Close(); err != nil {
		t.Errorf("Failed to close temp file: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		workers.StartHotReloader(ctx, config.NewConfigStore(tmpFile.Name()))
		close(done)
	}()

	cancel()

	select {
	case <-done:
		// success
	case <-time.After(2 * time.Second):
		t.Error("StartHotReloader did not stop after context cancellation")
	}
}

// Even with an invalid path, the reloader should start (logging the error)
// and exit cleanly when the context is cancelled.
func TestHotReloaderInvalidPathStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		workers.StartHotReloader(ctx, config.NewConfigStore("/nonexistent/path/to/config.yml"))
		close(done)
	}()

	cancel()

	select {
	case <-done:
		// success: started without panic and exited cleanly
	case <-time.After(2 * time.Second):
		t.Error("StartHotReloader did not stop after context cancellation with invalid path")
	}
}

// An external edit to the config file should be picked up by the reloader:
// the store publishes the new config and runs its subscribers.
func TestHotReloaderDetectsFileChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hot_reload.yml")
	initial := "services:\n  seed:\n    url: https://seed.example.com\n"
	if err := os.WriteFile(path, []byte(initial), 0644); err != nil {
		t.Fatalf("write initial config: %v", err)
	}

	cfgStore := config.NewConfigStore(path)
	if err := cfgStore.LoadFromFile(); err != nil {
		t.Fatalf("load initial config: %v", err)
	}

	reloaded := make(chan *config.Config, 16)
	cfgStore.Subscribe(func(_, next *config.Config) {
		select {
		case reloaded <- next:
		default:
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		workers.StartHotReloaderWithInterval(ctx, cfgStore, 20*time.Millisecond)
	}()
	defer func() {
		cancel()
		<-done
	}()

	// The reloader takes its baseline hash when it starts, which may land
	// after an early write. Write a new version each attempt so a later one
	// always differs from whatever the baseline captured.
	deadline := time.After(3 * time.Second)
	for n := 0; ; n++ {
		name := fmt.Sprintf("edited%d", n)
		edited := fmt.Sprintf("services:\n  %s:\n    url: https://%s.example.com\n", name, name)
		if err := os.WriteFile(path, []byte(edited), 0644); err != nil {
			t.Fatalf("write edited config: %v", err)
		}

		select {
		case next := <-reloaded:
			if _, ok := next.Services[name]; !ok {
				// Picked up an earlier version; keep going until we see ours.
				continue
			}
			if _, ok := cfgStore.Get().Services[name]; !ok {
				t.Fatalf("store did not publish reloaded config with service %q", name)
			}
			return
		case <-time.After(200 * time.Millisecond):
			// No reload yet; try again with a fresh version.
		case <-deadline:
			t.Fatal("hot reloader did not reload after the config file was edited")
		}
	}
}
