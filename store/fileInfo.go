package store

import (
	"errors"
	"goUp/config"
	"io/fs"
	"log/slog"
	"os"
	"time"
)

/*
For regular files returns the size in bytes; system-dependent for others

https://pkg.go.dev/io/fs#FileInfo.Size
*/
func GetDatabaseSize(cfg *config.Config) (int64, error) {
	if cfg == nil || cfg.Database_Location == nil {
		return 0, &config.NoConfigError{Field: "error getting size", Reason: "configuration not found in memory"}
	}
	loc := *cfg.Database_Location
	total := int64(0)
	for _, path := range []string{loc, loc + "-wal", loc + "-shm"} {
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return 0, err
		}
		total += info.Size()
	}
	return total, nil
}

/*
Returns last known modification time from the OS FileInfo
*/
func GetFileTimestamp(path string) (t time.Time, err error) {
	file, err := os.Open(path)
	if err != nil {
		slog.Error("Failed to open file while getting file timestamp", "error", err)
		return time.Now(), err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			t = time.Now()
			err = closeErr
		}
	}()
	fileInfo, err := file.Stat()
	if err != nil {
		slog.Error("Failed to get file information while getting file timestamp", "error", err)
		return time.Now(), err
	}
	return fileInfo.ModTime(), nil
}
