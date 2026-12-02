package db

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"syndirstat/internal/models"
)

// Database manages SQLite historical scan persistence and differential analysis
type Database struct {
	dbPath string
	db     *sql.DB
	mu     sync.RWMutex
}

// NewDatabase initializes SQLite storage with required schemas
func NewDatabase(dataDir string) (*Database, error) {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}

	dbPath := filepath.Join(dataDir, "syndirstat.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}
	// Single connection eliminates SQLITE_BUSY write contention in modernc.org/sqlite
	db.SetMaxOpenConns(1)

	// Performance and concurrency pragmas
	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA temp_store = MEMORY;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	for _, pragma := range pragmas {
		if _, err := db.Exec(pragma); err != nil {
			return nil, fmt.Errorf("failed executing pragma %s: %w", pragma, err)
		}
	}

	d := &Database{
		dbPath: dbPath,
		db:     db,
	}

	if err := d.migrate(); err != nil {
		return nil, err
	}

	return d, nil
}

func (d *Database) Close() error {
	return d.db.Close()
}

func (d *Database) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS snapshots (
		id TEXT PRIMARY KEY,
		created_at DATETIME NOT NULL,
		volume_path TEXT NOT NULL,
		root_path TEXT NOT NULL,
		total_bytes INTEGER NOT NULL,
		total_allocated INTEGER NOT NULL,
		total_files INTEGER NOT NULL,
		total_dirs INTEGER NOT NULL,
		duration_secs REAL NOT NULL,
		extensions_json TEXT,
		volume_info_json TEXT,
		tree_gzip BLOB NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_snapshots_created ON snapshots(created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_snapshots_root ON snapshots(root_path);

	CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS schedules (
		id TEXT PRIMARY KEY,
		path TEXT NOT NULL,
		frequency TEXT NOT NULL,
		hour INTEGER NOT NULL DEFAULT 3,
		minute INTEGER NOT NULL DEFAULT 0,
		weekday INTEGER NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1,
		last_run_at TEXT DEFAULT '',
		next_run_at TEXT DEFAULT '',
		last_status TEXT DEFAULT '',
		last_error TEXT DEFAULT '',
		created_at TEXT NOT NULL
	);
	`
	if _, err := d.db.Exec(schema); err != nil {
		return err
	}

	// Safe migrations for pre-existing databases
	for _, col := range []string{"volume_info_json TEXT", "meta_json TEXT"} {
		if _, err := d.db.Exec("ALTER TABLE snapshots ADD COLUMN " + col); err != nil {
			if !strings.Contains(err.Error(), "duplicate column") {
				return err
			}
		}
	}
	return nil
}

type snapshotMeta struct {
	RecycleBytes       int64                `json:"recycle_bytes"`
	SynoMetaBytes      int64                `json:"syno_meta_bytes"`
	HardlinkSavedBytes int64                `json:"hardlink_saved_bytes"`
	InaccessibleDirs   int64                `json:"inaccessible_dirs"`
	AccessErrors       []models.AccessError `json:"access_errors,omitempty"`
	BtrfsInfo          *models.BtrfsInfo    `json:"btrfs_info,omitempty"`
	TopChildren        []models.ShareSize   `json:"top_children,omitempty"`
}

func extractTopChildren(root *models.FileNode, maxCount int) []models.ShareSize {
	if root == nil || len(root.Children) == 0 {
		return nil
	}
	out := make([]models.ShareSize, 0, maxCount)
	for _, c := range root.Children {
		if !c.IsDir || c.Size <= 0 {
			continue
		}
		out = append(out, models.ShareSize{
			Name:      c.Name,
			Size:      c.Size,
			Allocated: c.Allocated,
		})
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

// ListSchedules returns all saved scan schedules ordered by creation date.
func (d *Database) ListSchedules() ([]models.ScanSchedule, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	rows, err := d.db.Query(`
		SELECT id, path, frequency, hour, minute, weekday, enabled,
		       COALESCE(last_run_at, ''), COALESCE(next_run_at, ''),
		       COALESCE(last_status, ''), COALESCE(last_error, ''), created_at
		FROM schedules
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []models.ScanSchedule{}
	for rows.Next() {
		var s models.ScanSchedule
		var enabledInt int
		var lastRun, nextRun, created string
		if err := rows.Scan(
			&s.ID, &s.Path, &s.Frequency, &s.Hour, &s.Minute, &s.Weekday,
			&enabledInt, &lastRun, &nextRun, &s.LastStatus, &s.LastError, &created,
		); err != nil {
			return nil, err
		}
		s.Enabled = enabledInt != 0
		if lastRun != "" {
			if t, err := time.Parse(time.RFC3339, lastRun); err == nil {
				s.LastRunAt = &t
			}
		}
		if nextRun != "" {
			if t, err := time.Parse(time.RFC3339, nextRun); err == nil {
				s.NextRunAt = &t
			}
		}
		s.CreatedAt, _ = time.Parse(time.RFC3339, created)
		list = append(list, s)
	}
	return list, rows.Err()
}

// GetSchedule retrieves a single schedule by ID.
func (d *Database) GetSchedule(id string) (*models.ScanSchedule, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var s models.ScanSchedule
	var enabledInt int
	var lastRun, nextRun, created string
	err := d.db.QueryRow(`
		SELECT id, path, frequency, hour, minute, weekday, enabled,
		       COALESCE(last_run_at, ''), COALESCE(next_run_at, ''),
		       COALESCE(last_status, ''), COALESCE(last_error, ''), created_at
		FROM schedules WHERE id = ?
	`, id).Scan(
		&s.ID, &s.Path, &s.Frequency, &s.Hour, &s.Minute, &s.Weekday,
		&enabledInt, &lastRun, &nextRun, &s.LastStatus, &s.LastError, &created,
	)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("schedule not found: %s", id)
	}
	if err != nil {
		return nil, err
	}
	s.Enabled = enabledInt != 0
	if lastRun != "" {
		if t, err := time.Parse(time.RFC3339, lastRun); err == nil {
			s.LastRunAt = &t
		}
	}
	if nextRun != "" {
		if t, err := time.Parse(time.RFC3339, nextRun); err == nil {
			s.NextRunAt = &t
		}
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return &s, nil
}

// SaveSchedule inserts or updates a scan schedule.
func (d *Database) SaveSchedule(s *models.ScanSchedule) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now().UTC()
	}

	enabledInt := 0
	if s.Enabled {
		enabledInt = 1
	}
	var lastRun, nextRun string
	if s.LastRunAt != nil {
		lastRun = s.LastRunAt.UTC().Format(time.RFC3339)
	}
	if s.NextRunAt != nil {
		nextRun = s.NextRunAt.UTC().Format(time.RFC3339)
	}

	_, err := d.db.Exec(`
		INSERT INTO schedules (
			id, path, frequency, hour, minute, weekday, enabled,
			last_run_at, next_run_at, last_status, last_error, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			path = excluded.path,
			frequency = excluded.frequency,
			hour = excluded.hour,
			minute = excluded.minute,
			weekday = excluded.weekday,
			enabled = excluded.enabled,
			last_run_at = excluded.last_run_at,
			next_run_at = excluded.next_run_at,
			last_status = excluded.last_status,
			last_error = excluded.last_error
	`,
		s.ID, s.Path, s.Frequency, s.Hour, s.Minute, s.Weekday, enabledInt,
		lastRun, nextRun, s.LastStatus, s.LastError, s.CreatedAt.UTC().Format(time.RFC3339),
	)
	return err
}

// DeleteSchedule removes a scan schedule by ID.
func (d *Database) DeleteSchedule(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, err := d.db.Exec("DELETE FROM schedules WHERE id = ?", id)
	return err
}

// GetSettings retrieves persisted AppSettings or returns defaults.
func (d *Database) GetSettings() (models.AppSettings, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	settings := models.DefaultSettings()
	var raw string
	err := d.db.QueryRow("SELECT value FROM settings WHERE key = 'app_settings'").Scan(&raw)
	if err == sql.ErrNoRows {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return models.DefaultSettings(), nil
	}
	return settings, nil
}

// SaveSettings persists AppSettings as JSON in SQLite.
func (d *Database) SaveSettings(s models.AppSettings) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = d.db.Exec(
		"INSERT INTO settings (key, value) VALUES ('app_settings', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		string(raw),
	)
	return err
}

// SaveSnapshot compresses and saves a full scan snapshot. The tree is streamed straight
// into gzip (no intermediate JSON copy) before the write lock is taken.
func (d *Database) SaveSnapshot(s *models.ScanSnapshot) (string, error) {
	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now()
	}

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(gw).Encode(s.Root); err != nil {
		return "", fmt.Errorf("failed encoding tree: %w", err)
	}
	if err := gw.Close(); err != nil {
		return "", fmt.Errorf("failed closing gzip writer: %w", err)
	}

	extsJSON, _ := json.Marshal(s.Extensions)
	var volJSON string
	if s.VolumeInfo != nil {
		if vb, err := json.Marshal(s.VolumeInfo); err == nil {
			volJSON = string(vb)
		}
	}
	metaJSON, _ := json.Marshal(snapshotMeta{
		RecycleBytes:       s.RecycleBytes,
		SynoMetaBytes:      s.SynoMetaBytes,
		HardlinkSavedBytes: s.HardlinkSavedBytes,
		InaccessibleDirs:   s.InaccessibleDirs,
		AccessErrors:       s.AccessErrors,
		BtrfsInfo:          s.BtrfsInfo,
		TopChildren:        extractTopChildren(s.Root, 10),
	})

	query := `
	INSERT INTO snapshots (
		id, created_at, volume_path, root_path, total_bytes, total_allocated,
		total_files, total_dirs, duration_secs, extensions_json, volume_info_json, meta_json, tree_gzip
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
	`
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec(
		query,
		s.ID,
		s.CreatedAt.UTC().Format(time.RFC3339),
		s.VolumePath,
		s.RootPath,
		s.TotalBytes,
		s.TotalAllocated,
		s.TotalFiles,
		s.TotalDirs,
		s.DurationSecs,
		string(extsJSON),
		volJSON,
		string(metaJSON),
		buf.Bytes(),
	)
	if err != nil {
		return "", fmt.Errorf("failed inserting snapshot: %w", err)
	}

	return s.ID, nil
}

// ListSnapshots returns summary list of historical scans
func (d *Database) ListSnapshots(limit int) ([]models.SnapshotSummary, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if limit <= 0 {
		limit = 100
	}

	query := `
	SELECT id, created_at, volume_path, root_path, total_bytes, total_allocated, total_files, total_dirs, duration_secs, COALESCE(meta_json, '')
	FROM snapshots
	ORDER BY created_at DESC
	LIMIT ?;
	`
	rows, err := d.db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	summaries := []models.SnapshotSummary{}
	for rows.Next() {
		var s models.SnapshotSummary
		var createdAtStr, metaJSON string
		if err := rows.Scan(
			&s.ID, &createdAtStr, &s.VolumePath, &s.RootPath,
			&s.TotalBytes, &s.TotalAllocated, &s.TotalFiles, &s.TotalDirs, &s.DurationSecs, &metaJSON,
		); err != nil {
			return nil, err
		}
		s.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
		if metaJSON != "" {
			var meta snapshotMeta
			if json.Unmarshal([]byte(metaJSON), &meta) == nil && len(meta.TopChildren) > 0 {
				s.TopChildren = meta.TopChildren
			}
		}
		summaries = append(summaries, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return summaries, nil
}

// LatestSnapshotForRoot returns the newest snapshot summary for an exact root path, or nil.
func (d *Database) LatestSnapshotForRoot(rootPath string) (*models.SnapshotSummary, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var s models.SnapshotSummary
	var createdAtStr string
	err := d.db.QueryRow(`
		SELECT id, created_at, volume_path, root_path, total_bytes, total_allocated, total_files, total_dirs, duration_secs
		FROM snapshots WHERE root_path = ? ORDER BY created_at DESC LIMIT 1
	`, rootPath).Scan(
		&s.ID, &createdAtStr, &s.VolumePath, &s.RootPath,
		&s.TotalBytes, &s.TotalAllocated, &s.TotalFiles, &s.TotalDirs, &s.DurationSecs,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
	return &s, nil
}

// GetKV reads a raw value from the settings key/value table.
func (d *Database) GetKV(key string) (string, bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var v string
	err := d.db.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetKV upserts a raw value in the settings key/value table.
func (d *Database) SetKV(key, value string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec(
		"INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		key, value,
	)
	return err
}

// DeleteKV removes a key from the settings key/value table.
func (d *Database) DeleteKV(key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("DELETE FROM settings WHERE key = ?", key)
	return err
}

// GetSnapshot retrieves and decompresses a full snapshot by ID. Only the row read holds
// the lock; the (potentially large) tree decode streams afterwards.
func (d *Database) GetSnapshot(id string) (*models.ScanSnapshot, error) {
	query := `
	SELECT id, created_at, volume_path, root_path, total_bytes, total_allocated,
	       total_files, total_dirs, duration_secs, COALESCE(extensions_json, ''),
	       COALESCE(volume_info_json, ''), COALESCE(meta_json, ''), tree_gzip
	FROM snapshots
	WHERE id = ?;
	`

	var s models.ScanSnapshot
	var createdAtStr, extsJSON, volJSON, metaJSON string
	var gzipData []byte

	d.mu.RLock()
	err := d.db.QueryRow(query, id).Scan(
		&s.ID, &createdAtStr, &s.VolumePath, &s.RootPath,
		&s.TotalBytes, &s.TotalAllocated, &s.TotalFiles, &s.TotalDirs,
		&s.DurationSecs, &extsJSON, &volJSON, &metaJSON, &gzipData,
	)
	d.mu.RUnlock()
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("snapshot not found: %s", id)
		}
		return nil, err
	}

	s.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
	if extsJSON != "" {
		_ = json.Unmarshal([]byte(extsJSON), &s.Extensions)
	}
	if volJSON != "" {
		var vol models.VolumeInfo
		if err := json.Unmarshal([]byte(volJSON), &vol); err == nil {
			s.VolumeInfo = &vol
		}
	}
	if metaJSON != "" {
		var meta snapshotMeta
		if err := json.Unmarshal([]byte(metaJSON), &meta); err == nil {
			s.RecycleBytes = meta.RecycleBytes
			s.SynoMetaBytes = meta.SynoMetaBytes
			s.HardlinkSavedBytes = meta.HardlinkSavedBytes
			s.InaccessibleDirs = meta.InaccessibleDirs
			s.AccessErrors = meta.AccessErrors
			s.BtrfsInfo = meta.BtrfsInfo
		}
	}

	// Decompress and stream-decode the tree
	gr, err := gzip.NewReader(bytes.NewReader(gzipData))
	if err != nil {
		return nil, fmt.Errorf("failed initializing gzip reader: %w", err)
	}
	defer gr.Close()

	var rootNode models.FileNode
	if err := json.NewDecoder(gr).Decode(&rootNode); err != nil {
		return nil, fmt.Errorf("failed decoding tree: %w", err)
	}
	s.Root = &rootNode

	return &s, nil
}

// DeleteSnapshot removes a historical snapshot
func (d *Database) DeleteSnapshot(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, err := d.db.Exec("DELETE FROM snapshots WHERE id = ?", id)
	return err
}

// PruneRetention enforces snapshot retention policies
func (d *Database) PruneRetention(maxDays int, maxCount int) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	var deletedCount int64

	// Prune by date
	if maxDays > 0 {
		cutoff := time.Now().UTC().AddDate(0, 0, -maxDays).Format(time.RFC3339)
		res, err := d.db.Exec("DELETE FROM snapshots WHERE created_at < ?", cutoff)
		if err != nil {
			return deletedCount, err
		}
		n, _ := res.RowsAffected()
		deletedCount += n
	}

	// Prune by count
	if maxCount > 0 {
		query := `
		DELETE FROM snapshots WHERE id NOT IN (
			SELECT id FROM snapshots ORDER BY created_at DESC LIMIT ?
		);
		`
		res, err := d.db.Exec(query, maxCount)
		if err != nil {
			return deletedCount, err
		}
		n, _ := res.RowsAffected()
		deletedCount += n
	}

	return deletedCount, nil
}
