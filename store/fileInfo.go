package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"goUp/config"
	"io"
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

// ctxReader checks ctx before every Read so a cancel or deadline stops a
// long copy between chunks. It cannot interrupt a single blocked read.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Hash returns the SHA-256 of the file's contents, stopping early if ctx is
// cancelled or its deadline passes.
func Hash(ctx context.Context, name string) (_ [32]byte, err error) {
	f, err := os.Open(name)
	if err != nil {
		return [32]byte{}, err
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	h := sha256.New()
	if _, err = io.Copy(h, ctxReader{ctx, f}); err != nil {
		return [32]byte{}, err
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum, nil
}
