package workers

import (
	"context"
	"goUp/config"
	"goUp/store"
	"log/slog"
	"time"
)

// StartHotReloader polls the store's config file and republishes it through
// the store when it is edited externally. The store's subscribers (reschedule,
// websocket notice, database GC) run as part of Reload.
func StartHotReloader(ctx context.Context, cfgStore *config.ConfigStore) {
	startHotReloader(ctx, cfgStore, 5*time.Second)
}

// StartHotReloaderWithInterval is StartHotReloader with a configurable poll
// interval. Intended for tests that need the reloader to fire quickly.
func StartHotReloaderWithInterval(ctx context.Context, cfgStore *config.ConfigStore, interval time.Duration) {
	startHotReloader(ctx, cfgStore, interval)
}

func startHotReloader(ctx context.Context, cfgStore *config.ConfigStore, interval time.Duration) {
	path := cfgStore.Path()
	timeout := interval / 2
	hctx, cancel := context.WithTimeout(ctx, timeout)
	lastHash, err := store.Hash(hctx, path)
	cancel()
	if err != nil {
		slog.Error("Failed to get file information while starting hot reloading service", "error", err)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			hctx, cancel := context.WithTimeout(ctx, timeout)
			h, err := store.Hash(hctx, path)
			cancel()
			if err != nil {
				slog.Error("Failed to get file information while reloading", "error", err)
				continue
			}
			if h == lastHash {
				continue
			}
			lastHash = h
			// Reload skips content the store wrote itself (hash match), so
			// program writes don't trigger a redundant reload.
			changed, err := cfgStore.Reload()
			if err != nil {
				// keep serving the last good config; a later save may fix it
				slog.Error("Hot reload failed loading config", "error", err)
				continue
			}
			if !changed {
				slog.Info("Config updated by program, skipping redundant hot reload")
				continue
			}
			slog.Info("File change detected, configuration reloaded")
		case <-ctx.Done():
			slog.Info("Reloader Worker recieved termination signal")
			return
		}
	}
}
