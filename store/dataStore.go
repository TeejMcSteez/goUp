package store

import (
	"context"
	"database/sql"
	"fmt"
	"goUp/config"
	migrations "goUp/db/migrations"
	"goUp/db/startup"
	database "goUp/internal/db"
	"goUp/types"
	"goUp/utils"
	"log/slog"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

// Returns a pointer to the db client
// Db is in WAL mode and the maximum number of open connections are one
func InitDB(cfg *config.Config) (*sql.DB, error) {
	var conn_string string
	if cfg == nil {
		return nil, &config.NoConfigError{Field: "Configuration", Reason: "Not found"}
	}
	if cfg.Database_Location != nil {
		conn_string = *cfg.Database_Location + "?_pragma=journal_mode(WAL)"
	} else {
		return nil, &config.NoConfigError{Field: "db_path", Reason: "Not found"}
	}
	db, err := sql.Open("sqlite", conn_string)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	if err := runMigrations(db); err != nil {
		return nil, err
	}
	if err := runStartupScripts(db); err != nil {
		return nil, err
	}

	slog.Info("Database ready for queries")
	return db, nil
}

// runMigrations applies the goose migration set in db/migrations.
//
// Databases that predate goose (every database created before this change
// shipped) already have some or all of that schema history applied via the
// old hand-rolled DDL in this file. bootstrapLegacyVersion detects that case
// and marks the already-applied migrations as done without re-running them,
// so goose only executes genuinely new migrations against those databases.
func runMigrations(db *sql.DB) error {
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("failed to set goose dialect: %w", err)
	}
	if err := bootstrapLegacyVersion(db); err != nil {
		return fmt.Errorf("failed to baseline goose version for existing database: %w", err)
	}
	if err := goose.Up(db, "."); err != nil {
		return fmt.Errorf("failed to run database migrations: %w", err)
	}
	return nil
}

// runStartupScripts runs the goose scripts in db/startup. Versioning is off so
// they run on every start, and the global registry is off to leave out the Go
// migrations in db/migrations.
func runStartupScripts(db *sql.DB) error {
	p, err := goose.NewProvider(goose.DialectSQLite3, db, startup.FS,
		goose.WithDisableVersioning(true), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return fmt.Errorf("failed to load startup scripts: %w", err)
	}
	if _, err := p.Up(context.Background()); err != nil {
		return fmt.Errorf("failed to run startup scripts: %w", err)
	}
	return nil
}

// bootstrapLegacyVersion marks migrations that already ran via the old
// hand-rolled schema setup as applied, without re-running them, so goose
// only executes new migrations against a database that predates it.
//
// goose.EnsureDBVersion creates its own version-tracking table
// (goose_db_version) the first time it's called against a database. A
// version of 0 there means goose has never touched this database before —
// which is true for every database that exists today, since goose is only
// being introduced now. If service_data already exists at that point, this
// is one of those pre-goose databases, and we inspect its current schema to
// figure out which migrations already happened before marking them applied.
func bootstrapLegacyVersion(db *sql.DB) error {
	current, err := goose.EnsureDBVersion(db)
	if err != nil {
		return err
	}
	if current > 0 {
		// goose has run against this database before; nothing to baseline.
		return nil
	}

	var tableExists int
	if err := db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'service_data'`,
	).Scan(&tableExists); err != nil {
		return err
	}
	if tableExists == 0 {
		// Brand-new database — let goose create everything for real.
		return nil
	}

	// service_data already exists, so migration 1 (table + indexes) and
	// migration 2 (response time normalization, which the old code ran on
	// every boot) already happened under the old hand-rolled setup.
	baseline := []int64{1, 2}

	var hasActive int
	if err := db.QueryRow(
		`SELECT count(*) FROM pragma_table_info('service_data') WHERE name = 'active'`,
	).Scan(&hasActive); err != nil {
		return err
	}
	if hasActive == 1 {
		baseline = append(baseline, 3)
	}

	for _, version := range baseline {
		if _, err := db.Exec(
			`INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, 1)`, version,
		); err != nil {
			return err
		}
	}
	return nil
}

// formatResponseTime formats nanoseconds into a frontend-friendly string.
// Output is always in ms or s to match the frontend parseMs regex.
// Trailing zeros and the decimal point are stripped (e.g. "12.00ms" → "12ms").
func formatResponseTime(ns int64) string {
	trimFloat := func(f float64, prec int) string {
		s := strconv.FormatFloat(f, 'f', prec, 64)
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
		return s
	}
	switch {
	case ns >= int64(time.Second):
		return trimFloat(float64(ns)/float64(time.Second), 2) + "s"
	case ns >= int64(time.Millisecond):
		return trimFloat(float64(ns)/float64(time.Millisecond), 2) + "ms"
	default:
		// Sub-millisecond: express as fractional ms so the frontend regex still matches
		return trimFloat(float64(ns)/float64(time.Millisecond), 3) + "ms"
	}
}

// rowToServiceData converts a sqlc-generated row into the ServiceData shape
// used throughout the rest of the app.
func rowToServiceData(d database.ServiceDatum) (types.ServiceData, error) {
	s := types.ServiceData{
		ServiceURL:          d.ServiceUrl.String,
		ServiceName:         d.ServiceName.String,
		ServiceDescription:  d.ServiceDescription.String,
		ServiceHTTPResponse: d.ServiceHttpResponse.String,
		ServiceAPIResponse:  d.ServiceApiResponse.String,
		ServiceResponseTime: d.ServiceResponseTime.Int64,
		Error:               d.Error != 0,
		Active:              d.Active != 0,
	}
	var err error
	s.Timestamp, err = time.Parse(time.RFC3339Nano, d.Timestamp.String)
	if err != nil {
		slog.Error("Error parsing timestamp in scan", "error", err)
	}
	return s, err
}

func rowToTlsStatus(t database.TlsStatus) types.TlsStatus {
	firstSeen, err := time.Parse(time.RFC3339Nano, t.FirstSeen)
	if err != nil {
		slog.Error("failed to parse row first seen to time", "error", err)
	}
	lastChecked, err := time.Parse(time.RFC3339Nano, t.LastChecked)
	if err != nil {
		slog.Error("failed to parse row last checked to time", "error", err)
	}
	return types.TlsStatus{
		ServiceName:  t.ServiceName,
		Fingerprint:  t.Fingerprint,
		Not_after:    time.Unix(t.NotAfter, 0),
		Subject:      t.Subject.String,
		Issuer:       t.Issuer.String,
		Is_expired:   t.IsExpired == 1,
		Chain:        t.Chain.String,
		First_seen:   firstSeen,
		Last_checked: lastChecked,
	}
}

func toInsertParams(sd types.ServiceData) database.InsertDataParams {
	return database.InsertDataParams{
		ServiceUrl:          sql.NullString{String: sd.ServiceURL, Valid: true},
		ServiceName:         sql.NullString{String: sd.ServiceName, Valid: true},
		ServiceDescription:  sql.NullString{String: sd.ServiceDescription, Valid: true},
		ServiceHttpResponse: sql.NullString{String: sd.ServiceHTTPResponse, Valid: true},
		ServiceApiResponse:  sql.NullString{String: sd.ServiceAPIResponse, Valid: true},
		ServiceResponseTime: sql.NullInt64{Int64: sd.ServiceResponseTime, Valid: true},
		Timestamp:           sql.NullString{String: sd.Timestamp.Format(time.RFC3339Nano), Valid: true},
		Error:               utils.BoolToInt(sd.Error),
		Active:              utils.BoolToInt(sd.Active),
	}
}

func toTlsparams(t types.TlsStatus) database.InsertTlsStatusParams {
	return database.InsertTlsStatusParams{
		ServiceName: t.ServiceName,
		Fingerprint: t.Fingerprint,
		NotAfter:    t.Not_after.Unix(),
		Subject:     sql.NullString{String: t.Subject},
		Issuer:      sql.NullString{String: t.Issuer},
		IsExpired:   utils.BoolToInt(t.Is_expired),
		Chain:       sql.NullString{String: t.Chain},
		FirstSeen:   t.First_seen.Format(time.RFC3339Nano),
		LastChecked: t.Last_checked.Format(time.RFC3339Nano),
	}
}

func InsertData(db *sql.DB, sd types.ServiceData) error {
	q := database.New(db)
	return q.InsertData(context.Background(), toInsertParams(sd))
}

func UpsertTls(db *sql.DB, t types.TlsStatus) error {
	return database.New(db).InsertTlsStatus(context.Background(), toTlsparams(t))
}

func PersistCycle(db *sql.DB, all []types.ServiceData, tls []types.TlsStatus) error {
	ctx := context.Background()
	opts := sql.TxOptions{
		Isolation: 0,
		ReadOnly:  false,
	}
	tx, err := db.BeginTx(ctx, &opts)
	if err != nil {
		return fmt.Errorf("begin cycle tx: %w", err)
	}
	q := database.New(tx)

	for _, sd := range all {
		if err := q.InsertData(ctx, toInsertParams(sd)); err != nil {
			slog.Error("insert data", "svc", sd.ServiceName, "error", err)
		}
	}
	for _, t := range tls {
		if err := q.InsertTlsStatus(ctx, toTlsparams(t)); err != nil {
			slog.Error("insert tls", "svc", t.ServiceName, "error", err)
		}
	}
	return tx.Commit()
}

// Gets all service data
func GetData(db *sql.DB) ([]types.ServiceData, error) {
	rows, err := database.New(db).GetAllData(context.Background())
	if err != nil {
		return nil, err
	}

	sd := []types.ServiceData{}
	// Behavior change with sqlc refactor
	// If a timestamp error occurs will return nill and err out without continuing struct creation
	// Could log the error and continue but still deciding on wanted outcome
	for _, r := range rows {
		s, err := rowToServiceData(r)
		if err != nil {
			return nil, err
		}
		sd = append(sd, s)
	}
	return sd, nil
}

// Gets recent data defined by total number of service endpoints
// GetRecentData returns the latest row per service. With a non-nil cfg, rows
// for services no longer in config are dropped; nil cfg returns everything.
func GetRecentData(db *sql.DB, cfg *config.Config) ([]types.ServiceData, error) {
	rows, err := database.New(db).GetRecentData(context.Background())
	if err != nil {
		return nil, err
	}

	// Snapshot current live services to filter out stale DB rows that may
	// exist due to renames or deletes not yet garbage-collected, and to
	// overlay the current Active state — a row's stored Active value is
	// only a snapshot from whenever it was last written, which goes stale
	// the moment a service is toggled and stops being fetched.
	liveServices := make(map[string]config.Service)
	if cfg != nil {
		liveServices = cfg.Services
	}

	sd := []types.ServiceData{}
	for _, r := range rows {
		s, err := rowToServiceData(r)
		if err != nil {
			return nil, err
		}
		if len(liveServices) == 0 {
			sd = append(sd, s)
			continue
		}
		if svc, ok := liveServices[s.ServiceName]; ok {
			s.Active = svc.IsActive()
			sd = append(sd, s)
		}
	}
	return sd, nil
}

// alignRt aligns every service's response times onto one shared, ascending
// unix-second time axis. Values are microseconds; 0 marks "no sample".
func alignRt(rts []database.ServiceDatum, typ byte, seq uint32) types.ResponseTimePayload {
	type sample struct {
		ts uint32
		us uint32
	}
	byName := make(map[string][]sample)
	tsSet := make(map[uint32]struct{})
	for _, rt := range rts {
		if !rt.ServiceName.Valid ||
			!rt.ServiceResponseTime.Valid ||
			rt.ServiceResponseTime.Int64 <= 0 ||
			// skip failed services for response time
			// as only valid responses should be considered
			// also to now majorly skew the graph because of timeouts
			rt.Error == 1 {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, rt.Timestamp.String)
		if err != nil {
			slog.Error("Error parsing response time timestamp for response time snapshot", "error", err)
			continue
		}
		// If wanting to increase/decrease precision adjust division value to duration
		// example: rt.ServiceResponseTime.Int64 / int64(time.Millisecond)
		us := rt.ServiceResponseTime.Int64 / int64(time.Microsecond)
		// 0 is the "no sample" sentinel, so sub-microsecond responses round up
		us = min(max(us, 1), math.MaxUint32)
		ts := uint32(t.Unix())
		byName[rt.ServiceName.String] = append(byName[rt.ServiceName.String], sample{ts, uint32(us)})
		tsSet[ts] = struct{}{}
	}

	// Sorted names keep column order (and chart colours) stable across requests
	names := slices.Sorted(maps.Keys(byName))
	ts := slices.Sorted(maps.Keys(tsSet))
	row := make(map[uint32]int, len(ts))
	for i, t := range ts {
		row[t] = i
	}

	cols := make([][]uint32, len(names))
	for c, name := range names {
		col := make([]uint32, len(ts))
		// Multiple samples in the same second: the last one written wins
		for _, s := range byName[name] {
			col[row[s.ts]] = s.us
		}
		cols[c] = col
	}

	return types.ResponseTimePayload{
		Typ:     typ,
		Names:   names,
		Ts:      ts,
		Cols:    cols,
		Seq:     seq,
		MaxRows: 15000,
	}
}

// filterRtRange keeps rows whose timestamp falls within [from, to] (inclusive)
// skips invalid rows
func filterRtRange(rts []database.ServiceDatum, from time.Time, to time.Time) []database.ServiceDatum {
	filtered := []database.ServiceDatum{}
	for _, rt := range rts {
		if !rt.Timestamp.Valid {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, rt.Timestamp.String)
		if err != nil {
			slog.Error("error parsing response timestamp for range filter", "error", err)
			continue
		}
		if !ts.Before(from) && !ts.After(to) {
			filtered = append(filtered, rt)
		}
	}
	return filtered
}

// BuildRtSnapshot aligns every service's response times onto one shared,
// ascending unix-second time axis for the binary /api/rt frame.
// Values are microseconds; 0 marks "no sample" for that service at that time.
func BuildRtSnapshot(db *sql.DB) (types.ResponseTimePayload, error) {
	rts, err := GetNanoSecondResponseTimes(db)
	if err != nil {
		slog.Error("failed getting all data for response time snapshot", "error", err)
		return types.ResponseTimePayload{}, err
	}

	return alignRt(rts, types.FrameSnapshot, 0), nil
}

// Builds snapshot for given range allowing filtering from start on the frontend
func BuildRtSnapshotRange(db *sql.DB, from time.Time, to time.Time) (types.ResponseTimePayload, error) {
	rts, err := GetNanoSecondResponseTimes(db)
	if err != nil {
		slog.Error("failed getting all data for response time snapshot range", "error", err)
		return types.ResponseTimePayload{}, err
	}
	filtered := filterRtRange(rts, from, to)
	return alignRt(filtered, types.FrameSnapshot, 1), nil
}

// StreamRt reads the samples in [from, to] (inclusive, second precision) page
// by page and passes each page to emit as soon as it is read: a snapshot
// payload first, then appends, with Seq counting up from 0. An empty range
// emits nothing. It stops at the first error from emit or ctx.
//
// The pool has a single connection, so no query is open while emit runs; a
// slow consumer never blocks other database users.
//
// Pages follow insertion order. Ts is ascending within a payload, but checks
// in one fetch cycle finish at different times, so neighbouring payloads may
// overlap slightly. Names holds only the services present in that page.
// Consumers must merge by timestamp and name.
func StreamRt(ctx context.Context, db *sql.DB, from, to time.Time, pageSize int, emit func(types.ResponseTimePayload) error) error {
	q := database.New(db)
	typ := types.FrameSnapshot
	var after int64
	var seq uint32
	for {
		page, err := q.GetRtPage(ctx, database.GetRtPageParams{
			AfterID:  after,
			FromUnix: from.Unix(),
			ToUnix:   to.Unix(),
			PageSize: int64(pageSize),
		})
		if err != nil {
			return fmt.Errorf("read response time page: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		after = page[len(page)-1].ID

		rts := make([]database.ServiceDatum, len(page))
		for i, r := range page {
			rts[i] = database.ServiceDatum{
				ServiceName:         r.ServiceName,
				ServiceResponseTime: r.ServiceResponseTime,
				Timestamp:           r.Timestamp,
			}
		}
		if p := alignRt(rts, typ, seq); len(p.Ts) > 0 {
			if err := emit(p); err != nil {
				return err
			}
			typ = types.FrameAppend
			seq++
		}
		if len(page) < pageSize {
			return nil
		}
	}
}

// Gets response time snapshot within range (inclusive)
// Filtering happens in Go as SQLite has no inherit way to compare timestamps stored a strings
func GetRtAppend(db *sql.DB, from time.Time, to time.Time) (types.ResponseTimePayload, error) {
	rts, err := GetNanoSecondResponseTimes(db)
	if err != nil {
		slog.Error("failed getting all data for response time append", "error", err)
		return types.ResponseTimePayload{}, err
	}
	filtered := filterRtRange(rts, from, to)
	return alignRt(filtered, types.FrameAppend, 1), nil
}

// Gets data for a specific service
func GetDataForService(db *sql.DB, name string) ([]types.ServiceData, error) {
	rows, err := database.New(db).GetDataForService(context.Background(), sql.NullString{String: name, Valid: true})
	if err != nil {
		return nil, err
	}

	sd := []types.ServiceData{}
	for _, r := range rows {
		s, err := rowToServiceData(r)
		if err != nil {
			return nil, err
		}
		sd = append(sd, s)
	}
	return sd, nil
}

// Gets all data from table where errors did occur.
// sortOrder controls timestamp sort direction: "asc" or "desc" (default).
func GetErrorData(db *sql.DB, limit int, sortOrder string) ([]types.ServiceData, error) {
	q := database.New(db)

	// SQLite treats a negative LIMIT as "no limit".
	l := int64(-1)
	if limit > 0 {
		l = int64(limit)
	}

	var rows []database.ServiceDatum
	var err error
	if sortOrder == "asc" {
		rows, err = q.GetErrorDataAsc(context.Background(), l)
	} else {
		rows, err = q.GetErrorDataDesc(context.Background(), l)
	}
	if err != nil {
		return []types.ServiceData{}, err
	}

	sd := []types.ServiceData{}
	for _, r := range rows {
		s, err := rowToServiceData(r)
		if err != nil {
			return nil, err
		}
		sd = append(sd, s)
	}
	return sd, nil
}

// Gets response time for each service
// Returns { service: response_time }
func GetResponseTimes(db *sql.DB) ([]types.ServiceResponseTime, error) {
	rows, err := database.New(db).GetAllData(context.Background())
	if err != nil {
		return nil, err
	}

	var svcRespTimes []types.ServiceResponseTime
	for _, r := range rows {
		s, err := rowToServiceData(r)
		if err != nil {
			return nil, err
		}
		// only format went requesting ServiceResponseTime struct
		// backend/database logic operates off of nanoseconds
		svcRespTimes = append(svcRespTimes, types.ServiceResponseTime{Svc: s, ResponseTime: formatResponseTime(s.ServiceResponseTime)})
	}
	return svcRespTimes, nil
}

func GetNanoSecondResponseTimes(db *sql.DB) ([]database.ServiceDatum, error) {
	rows, err := database.New(db).GetAllData(context.Background())
	if err != nil {
		return nil, err
	}

	return rows, nil
}

func GetExpiredTls(db *sql.DB) ([]types.TlsStatus, error) {
	rows, err := database.New(db).GetTlsStatus(context.Background())
	if err != nil {
		return nil, err
	}

	var status []types.TlsStatus
	for _, r := range rows {
		status = append(status, rowToTlsStatus(r))
	}
	return status, nil
}

func UpdateServiceTls(db *sql.DB, oldName string, newName string) (retErr error) {
	return database.New(db).UpdateTlsServiceName(context.Background(), database.UpdateTlsServiceNameParams{ServiceName: newName, ServiceName_2: oldName})
}

// Clears all table information from service_data and reclaims unused pages
func ClearDatabase(db *sql.DB) (retErr error) {
	// Pass context with timeout
	// Otherwise insert can run before or after ClearDatabase
	// This can cause undeterminant outcomes
	// Passing new context will either clear to 0 rows or error
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := conn.Close(); err != nil {
			retErr = err
		}
	}()

	if err := database.New(conn).ClearServiceData(context.Background()); err != nil {
		return err
	}
	if _, err := conn.ExecContext(context.Background(), `PRAGMA journal_mode=DELETE;`); err != nil {
		return fmt.Errorf("clear completed but could not switch journal mode: %w", err)
	}
	if _, err := conn.ExecContext(context.Background(), `VACUUM;`); err != nil {
		return fmt.Errorf("clear completed but VACUUM failed: %w", err)
	}
	if _, err := conn.ExecContext(context.Background(), `PRAGMA journal_mode=WAL;`); err != nil {
		return fmt.Errorf("vacuum completed but could not restore WAL mode: %w", err)
	}
	return retErr
}

// Cleans up database after exit
func CleanupDbFiles(cfg *config.Config) error {
	slog.Info("Cleaning up database file")
	if cfg == nil || cfg.Database_Location == nil {
		return fmt.Errorf("no database location configured, skipping cleanup")
	}
	if err := os.Remove(*cfg.Database_Location); err != nil {
		return err
	}
	slog.Info("Database file succesfully removed")
	return nil
}

func DbServiceDelete(db *sql.DB, service config.Service) error {
	if err := database.New(db).DeleteService(context.Background(), sql.NullString{String: service.Name, Valid: true}); err != nil {
		return err
	}

	slog.Info("Removed all instances of service", "service", service.Name)

	return nil
}

func DbServiceTlsDelete(db *sql.DB, service config.Service) error {
	if err := database.New(db).DeleteServiceTlsStatus(context.Background(), service.Name); err != nil {
		return err
	}

	slog.Info("Removed all instances of tls data", "service", service.Name)

	return nil
}

func DbServiceRename(db *sql.DB, oldName string, newName string) error {
	q := database.New(db)
	ctx := context.Background()

	if err := q.ServiceRename(ctx, database.ServiceRenameParams{
		ServiceName:   sql.NullString{String: newName, Valid: true},
		ServiceName_2: sql.NullString{String: oldName, Valid: true},
	}); err != nil {
		return err
	}

	slog.Info("Renamed service in database", "old_name", oldName, "new_name", newName)

	return nil
}

// DbSyncServices applies a config change to the database: renamed services
// keep their history under the new name, removed services lose their rows
// and TLS status. Register it as a ConfigStore subscriber so handler edits
// (Update) and file edits (Reload) are handled the same way.
func DbSyncServices(db *sql.DB, old, new *config.Config) {
	d := config.DiffServices(old, new)
	for oldName, newName := range d.Renamed {
		if err := DbServiceRename(db, oldName, newName); err != nil {
			slog.Error("rename service rows", "old_name", oldName, "new_name", newName, "ERROR", err)
		}
		if err := UpdateServiceTls(db, oldName, newName); err != nil {
			slog.Error("rename service tls", "old_name", oldName, "new_name", newName, "ERROR", err)
		}
	}
	for _, svc := range d.Removed {
		if err := DbServiceDelete(db, svc); err != nil {
			slog.Error("delete service rows", "service", svc.Name, "ERROR", err)
		}
		if err := DbServiceTlsDelete(db, svc); err != nil {
			slog.Error("delete service tls", "service", svc.Name, "ERROR", err)
		}
	}
}

func DbGarbageCollect(db *sql.DB, conf *config.Config) error {
	if conf == nil {
		return fmt.Errorf("no config loaded")
	}

	q := database.New(db)
	ctx := context.Background()

	services := config.ReadConfigServices(conf)

	if len(services) == 0 {
		if err := q.ClearServiceData(ctx); err != nil {
			return err
		}
		slog.Info("GC: removed all rows (no services in config)")
		return nil
	}

	names := make([]sql.NullString, 0, len(services))
	for name := range services {
		names = append(names, sql.NullString{String: name, Valid: true})
	}

	if err := q.Cleanup(ctx, names); err != nil {
		return err
	}

	slog.Info("GC: removed orphaned rows not matching current config")
	return nil
}

// Uses PingContext to check database health returning any errors
func CheckDatabaseHealth(ctx context.Context, db *sql.DB) error {
	if err := db.PingContext(ctx); err != nil {
		return err
	}

	var res string
	err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res)
	if err != nil {
		return err
	}

	if res != "ok" {
		return sql.ErrNoRows
	}

	return nil
}

// CreateDatabaseBackup writes a consistent snapshot of the whole database
// (all tables) to a new timestamped file. VACUUM INTO's optional schema name
// refers to an attached database ("main" = primary db file), not a table.
// VACUUM INTO fails if the target file already exists.
func CreateDatabaseBackup(db *sql.DB) (string, error) {
	path := fmt.Sprintf("goup-backup-%s.db", time.Now().Format("20060102-150405"))
	if err := BackupDatabaseTo(db, path); err != nil {
		return "", err
	}
	slog.Info("Database backup created", "path", path)
	return path, nil
}

// BackupDatabaseTo snapshots the whole database into path.
// path must not exist or must be an empty file (SQLite VACUUM INTO rule).
func BackupDatabaseTo(db *sql.DB, path string) error {
	_, err := db.Exec(`VACUUM main INTO ?`, path)
	return err
}
