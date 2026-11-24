package db

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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

// SaveSnapshot compresses and saves a full scan snapshot
func (d *Database) SaveSnapshot(s *models.ScanSnapshot) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now()
	}

	// Compress tree JSON to minimize disk footprint on the NAS
	treeBytes, err := json.Marshal(s.Root)
	if err != nil {
		return "", fmt.Errorf("failed marshaling tree: %w", err)
	}

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(treeBytes); err != nil {
		return "", fmt.Errorf("failed compressing tree: %w", err)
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
	})

	query := `
	INSERT INTO snapshots (
		id, created_at, volume_path, root_path, total_bytes, total_allocated,
		total_files, total_dirs, duration_secs, extensions_json, volume_info_json, meta_json, tree_gzip
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
	`
	_, err = d.db.Exec(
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
	SELECT id, created_at, volume_path, root_path, total_bytes, total_allocated, total_files, total_dirs, duration_secs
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
		var createdAtStr string
		if err := rows.Scan(
			&s.ID, &createdAtStr, &s.VolumePath, &s.RootPath,
			&s.TotalBytes, &s.TotalAllocated, &s.TotalFiles, &s.TotalDirs, &s.DurationSecs,
		); err != nil {
			return nil, err
		}
		s.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
		summaries = append(summaries, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return summaries, nil
}

// GetSnapshot retrieves and decompresses a full snapshot by ID
func (d *Database) GetSnapshot(id string) (*models.ScanSnapshot, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	query := `
	SELECT id, created_at, volume_path, root_path, total_bytes, total_allocated,
	       total_files, total_dirs, duration_secs, COALESCE(extensions_json, ''),
	       COALESCE(volume_info_json, ''), COALESCE(meta_json, ''), tree_gzip
	FROM snapshots
	WHERE id = ?;
	`
	row := d.db.QueryRow(query, id)

	var s models.ScanSnapshot
	var createdAtStr, extsJSON, volJSON, metaJSON string
	var gzipData []byte

	if err := row.Scan(
		&s.ID, &createdAtStr, &s.VolumePath, &s.RootPath,
		&s.TotalBytes, &s.TotalAllocated, &s.TotalFiles, &s.TotalDirs,
		&s.DurationSecs, &extsJSON, &volJSON, &metaJSON, &gzipData,
	); err != nil {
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

	// Decompress tree
	gr, err := gzip.NewReader(bytes.NewReader(gzipData))
	if err != nil {
		return nil, fmt.Errorf("failed initializing gzip reader: %w", err)
	}
	defer gr.Close()

	rawTree, err := io.ReadAll(gr)
	if err != nil {
		return nil, fmt.Errorf("failed reading decompressed tree: %w", err)
	}

	var rootNode models.FileNode
	if err := json.Unmarshal(rawTree, &rootNode); err != nil {
		return nil, fmt.Errorf("failed unmarshaling tree node: %w", err)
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

// CompareSnapshots analyzes structural differences between two historical scans
func (d *Database) CompareSnapshots(baseID, targetID string) (*models.ComparisonResult, error) {
	base, err := d.GetSnapshot(baseID)
	if err != nil {
		return nil, fmt.Errorf("failed loading base snapshot: %w", err)
	}
	target, err := d.GetSnapshot(targetID)
	if err != nil {
		return nil, fmt.Errorf("failed loading target snapshot: %w", err)
	}

	// Index files and directories of base snapshot
	baseFiles := make(map[string]*models.FileNode)
	baseDirs := make(map[string]*models.FileNode)
	indexTree(base.Root, baseFiles, baseDirs)

	// Index files and directories of target snapshot
	targetFiles := make(map[string]*models.FileNode)
	targetDirs := make(map[string]*models.FileNode)
	indexTree(target.Root, targetFiles, targetDirs)

	createdFiles := []models.ChangedFile{}
	deletedFiles := []models.ChangedFile{}
	modifiedFiles := []models.ChangedFile{}

	// Detect created and modified files
	for path, targetFile := range targetFiles {
		baseFile, exists := baseFiles[path]
		if !exists {
			createdFiles = append(createdFiles, models.ChangedFile{
				Path:     path,
				Name:     targetFile.Name,
				Ext:      targetFile.Ext,
				OldSize:  0,
				NewSize:  targetFile.Size,
				SizeDiff: targetFile.Size,
				OldMtime: 0,
				NewMtime: targetFile.Mtime,
				Change:   "created",
			})
		} else if baseFile.Size != targetFile.Size || baseFile.Mtime != targetFile.Mtime {
			modifiedFiles = append(modifiedFiles, models.ChangedFile{
				Path:     path,
				Name:     targetFile.Name,
				Ext:      targetFile.Ext,
				OldSize:  baseFile.Size,
				NewSize:  targetFile.Size,
				SizeDiff: targetFile.Size - baseFile.Size,
				OldMtime: baseFile.Mtime,
				NewMtime: targetFile.Mtime,
				Change:   "modified",
			})
		}
	}

	// Detect deleted files
	for path, baseFile := range baseFiles {
		if _, exists := targetFiles[path]; !exists {
			deletedFiles = append(deletedFiles, models.ChangedFile{
				Path:     path,
				Name:     baseFile.Name,
				Ext:      baseFile.Ext,
				OldSize:  baseFile.Size,
				NewSize:  0,
				SizeDiff: -baseFile.Size,
				OldMtime: baseFile.Mtime,
				NewMtime: 0,
				Change:   "deleted",
			})
		}
	}

	// Detect growing and shrinking directories
	growingDirs := []models.ChangedDirectory{}
	shrinkingDirs := []models.ChangedDirectory{}

	for path, targetDir := range targetDirs {
		baseDir, exists := baseDirs[path]
		if exists {
			diff := targetDir.Size - baseDir.Size
			if diff > 0 {
				growingDirs = append(growingDirs, models.ChangedDirectory{
					Path:     path,
					OldSize:  baseDir.Size,
					NewSize:  targetDir.Size,
					SizeDiff: diff,
					OldFiles: baseDir.Files,
					NewFiles: targetDir.Files,
				})
			} else if diff < 0 {
				shrinkingDirs = append(shrinkingDirs, models.ChangedDirectory{
					Path:     path,
					OldSize:  baseDir.Size,
					NewSize:  targetDir.Size,
					SizeDiff: diff,
					OldFiles: baseDir.Files,
					NewFiles: targetDir.Files,
				})
			}
		}
	}

	// Sort largest changes first
	sort.Slice(createdFiles, func(i, j int) bool { return createdFiles[i].SizeDiff > createdFiles[j].SizeDiff })
	sort.Slice(deletedFiles, func(i, j int) bool { return deletedFiles[i].SizeDiff < deletedFiles[j].SizeDiff })
	sort.Slice(modifiedFiles, func(i, j int) bool {
		d1 := abs(modifiedFiles[i].SizeDiff)
		d2 := abs(modifiedFiles[j].SizeDiff)
		return d1 > d2
	})
	sort.Slice(growingDirs, func(i, j int) bool { return growingDirs[i].SizeDiff > growingDirs[j].SizeDiff })
	sort.Slice(shrinkingDirs, func(i, j int) bool { return shrinkingDirs[i].SizeDiff < shrinkingDirs[j].SizeDiff })

	return &models.ComparisonResult{
		BaseSnapshotID:     base.ID,
		BaseCreatedAt:      base.CreatedAt,
		TargetSnapshotID:   target.ID,
		TargetCreatedAt:    target.CreatedAt,
		Path:               target.RootPath,
		NetBytesDiff:       target.TotalBytes - base.TotalBytes,
		NetFilesDiff:       target.TotalFiles - base.TotalFiles,
		CreatedFiles:       createdFiles,
		DeletedFiles:       deletedFiles,
		ModifiedFiles:      modifiedFiles,
		GrowingDirectories: growingDirs,
		ShrinkingDirs:      shrinkingDirs,
	}, nil
}

func indexTree(node *models.FileNode, files map[string]*models.FileNode, dirs map[string]*models.FileNode) {
	if node == nil {
		return
	}
	if node.IsDir {
		dirs[node.Path] = node
		for _, child := range node.Children {
			indexTree(child, files, dirs)
		}
	} else {
		files[node.Path] = node
	}
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
