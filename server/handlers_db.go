package server

import (
	"encoding/json"
	"fmt"
	"goUp/config"
	"goUp/store"
	"goUp/types"
	"log/slog"
	"net/http"
	"os"
	"time"
)

// @Summary Get database file size
// @Description Returns the database file size in bytes for regular files; system-dependent for others (see https://pkg.go.dev/io/fs#FileInfo.Size).
// @Tags database
// @Produce json
// @Success 200 {object} types.DatabaseSizePayload
// @Failure 405 {string} string "method not allowed"
// @Failure 500 {string} string "internal server error"
// @Router /api/db/size [get]
func (s *Server) GetDatabaseSize(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	size, err := store.GetDatabaseSize(s.cfgStore.Get())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err = json.NewEncoder(w).Encode(&types.DatabaseSizePayload{Size: size}); err != nil {
		slog.Error("failed to encode database size", "ERROR", err)
	}
}

// @Summary Get whether database persistence is enabled
// @Description Returns true when data is kept in the database across restarts.
// @Tags database
// @Produce json
// @Success 200 {boolean} bool "persistence enabled"
// @Failure 405 {string} string "method not allowed"
// @Router /api/db/persist [get]
func (s *Server) getDatabasePersistenceGet(w http.ResponseWriter, _ *http.Request) {
	persists := config.ReadConfigDatabasePersistence(s.cfgStore.Get())
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(persists); err != nil {
		slog.Error("failed to encode database persistence", "ERROR", err)
	}
}

// @Summary Toggle database persistence
// @Description Flips the persistence setting in the config. Returns an empty body on success.
// @Tags database
// @Success 200 "persistence toggled"
// @Failure 405 {string} string "method not allowed"
// @Failure 500 {string} string "internal server error"
// @Router /api/db/persist [post]
func (s *Server) getDatabasePersistencePost(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.UpdateConfigDatabasePersistence); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) GetDatabasePersistence(w http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		s.getDatabasePersistenceGet(w, req)
	case http.MethodPost:
		s.getDatabasePersistencePost(w, req)
	default:
		http.Error(w, "Invalid Request Method", http.StatusBadRequest)
	}
}

// @Summary Clear all data from the database
// @Description Deletes all stored check and TLS data. Irreversible.
// @Tags database
// @Produce json
// @Success 200 {object} map[string]bool "{\"ok\": true}"
// @Failure 405 {string} string "method not allowed"
// @Failure 500 {string} string "internal server error"
// @Router /api/db/clear [post]
func (s *Server) ClearDatabase(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if err := store.ClearDatabase(s.db); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, `{"ok":true}`); err != nil {
		slog.Error("failed to write clear database response", "ERROR", err)
	}
}

// @Summary Download a database backup
// @Description Creates a consistent snapshot of the whole SQLite database (VACUUM INTO) and returns it as a file download.
// @Tags database
// @Produce application/vnd.sqlite3
// @Success 200 {file} file "SQLite database file"
// @Header 200 {string} Content-Disposition "attachment; filename=goup-backup-<timestamp>.db"
// @Failure 405 {string} string "method not allowed"
// @Failure 500 {string} string "internal server error"
// @Router /api/db/backup [get]
func (s *Server) GetDbBackup(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}

	// Unique empty temp file per request: VACUUM INTO accepts an empty
	// target, and concurrent requests can't collide on the same name.
	tmp, err := os.CreateTemp("", "goup-backup-*.db")
	if err != nil {
		slog.Error("failed to create backup temp file", "ERROR", err)
		http.Error(w, "failed to create database backup", http.StatusInternalServerError)
		return
	}
	path := tmp.Name()
	if err := tmp.Close(); err != nil {
		slog.Error("failed to close temp database backup file", "PATH", path, "ERROR", err)
		return
	}
	defer func(path string) {
		if err := os.Remove(path); err != nil {
			slog.Error("failed to remove temp file from host", "PATH", path, "ERROR", err)
		}
	}(path)

	if err := store.BackupDatabaseTo(s.db, path); err != nil {
		slog.Error("failed to create database backup", "ERROR", err)
		http.Error(w, "failed to create database backup", http.StatusInternalServerError)
		return
	}

	f, err := os.Open(path)
	if err != nil {
		slog.Error("failed to open database backup", "ERROR", err)
		http.Error(w, "failed to send database backup", http.StatusInternalServerError)
		return
	}
	defer func(f *os.File) {
		if err := f.Close(); err != nil {
			slog.Error("failed to close temp file", "PATH", f.Name(), "ERROR", err)
		}
	}(f)

	now := time.Now()
	name := fmt.Sprintf("goup-backup-%s.db", now.Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	// ServeContent streams from disk and sets Content-Length.
	http.ServeContent(w, req, name, now, f)
}

func methodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}
