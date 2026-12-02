package models

import (
	"strings"
	"time"
)

// JoinPath joins a parent directory path and a child name without the cost of filepath.Join.
// Node paths are not stored in memory; they are rebuilt on demand from the root path.
func JoinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	if strings.HasSuffix(parent, "/") {
		return parent + name
	}
	return parent + "/" + name
}

// VolumeInfo describes a filesystem volume (e.g., /volume1)
type VolumeInfo struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	MountPath      string         `json:"mount_path"`
	TotalBytes     uint64         `json:"total_bytes"`
	UsedBytes      uint64         `json:"used_bytes"`
	FreeBytes      uint64         `json:"free_bytes"`
	PercentUsed    float64        `json:"percent_used"`
	FilesystemType string         `json:"filesystem_type"` // btrfs, ext4, etc.
	IsSynology     bool           `json:"is_synology"`
	Shares         []SharedFolder `json:"shares"`
}

// SharedFolder represents a top-level share on a volume
type SharedFolder struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsRecycle bool   `json:"is_recycle"`
}

// FileNode represents a single directory or file node in the treemap hierarchy.
// Full paths are intentionally not stored: they are derived from the snapshot root
// path plus the chain of names, which roughly halves memory on large volumes.
type FileNode struct {
	Name       string      `json:"name"`
	IsDir      bool        `json:"is_dir"`
	Size       int64       `json:"size"`          // Logical size in bytes
	Allocated  int64       `json:"allocated"`     // Physical block allocation (blocks * 512)
	Mtime      int64       `json:"mtime"`         // Unix timestamp seconds
	Ext        string      `json:"ext,omitempty"` // Extension (.mkv, .zip, etc.)
	Files      int64       `json:"files,omitempty"`
	Dirs       int64       `json:"dirs,omitempty"`
	Children   []*FileNode `json:"children,omitempty"`
	IsRecycle  bool        `json:"is_recycle,omitempty"`
	IsSynoMeta bool        `json:"is_syno_meta,omitempty"`
	Error      string      `json:"error,omitempty"`
}

// ExtensionStat aggregates storage consumed by a file extension
type ExtensionStat struct {
	Ext        string  `json:"ext"`
	Size       int64   `json:"size"`
	Allocated  int64   `json:"allocated"`
	Count      int64   `json:"count"`
	Percentage float64 `json:"percentage"`
}

// AccessError records a directory that could not be scanned due to permissions or I/O errors
type AccessError struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// BtrfsInfo captures filesystem-level Btrfs mount and accounting details
type BtrfsInfo struct {
	IsBtrfs        bool   `json:"is_btrfs"`
	MountPoint     string `json:"mount_point,omitempty"`
	MountOptions   string `json:"mount_options,omitempty"`
	Compression    string `json:"compression,omitempty"` // e.g. zstd, zlib, lzo, none
	Subvolume      string `json:"subvolume,omitempty"`
	UnaccountedGap int64  `json:"unaccounted_gap,omitempty"` // Volume used - scanned allocated (when scanning volume root)
}

// ScanSnapshot is a persisted historical snapshot of a filesystem scan
type ScanSnapshot struct {
	ID                 string          `json:"id"`
	CreatedAt          time.Time       `json:"created_at"`
	VolumePath         string          `json:"volume_path"`
	RootPath           string          `json:"root_path"`
	TotalBytes         int64           `json:"total_bytes"`
	TotalAllocated     int64           `json:"total_allocated"`
	TotalFiles         int64           `json:"total_files"`
	TotalDirs          int64           `json:"total_dirs"`
	DurationSecs       float64         `json:"duration_secs"`
	RecycleBytes       int64           `json:"recycle_bytes"`
	SynoMetaBytes      int64           `json:"syno_meta_bytes"`
	HardlinkSavedBytes int64           `json:"hardlink_saved_bytes"`
	InaccessibleDirs   int64           `json:"inaccessible_dirs"`
	AccessErrors       []AccessError   `json:"access_errors,omitempty"`
	Root               *FileNode       `json:"root,omitempty"`
	Extensions         []ExtensionStat `json:"extensions,omitempty"`
	VolumeInfo         *VolumeInfo     `json:"volume_info,omitempty"`
	BtrfsInfo          *BtrfsInfo      `json:"btrfs_info,omitempty"`
}

// ScanSchedule defines a recurring automated filesystem scan
type ScanSchedule struct {
	ID         string     `json:"id"`
	Path       string     `json:"path"`
	Frequency  string     `json:"frequency"` // "hourly", "daily", "weekly"
	Hour       int        `json:"hour"`      // 0-23 (for daily/weekly)
	Minute     int        `json:"minute"`    // 0-59
	Weekday    int        `json:"weekday"`   // 0=Sunday .. 6=Saturday (for weekly)
	Enabled    bool       `json:"enabled"`
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
	NextRunAt  *time.Time `json:"next_run_at,omitempty"`
	LastStatus string     `json:"last_status,omitempty"` // "ok", "error", "running", ""
	LastError  string     `json:"last_error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// ShareSize records the size of a top-level child directory inside a snapshot for per-folder trend charts.
type ShareSize struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Allocated int64  `json:"allocated"`
}

// SnapshotSummary is a lightweight representation for history listings
type SnapshotSummary struct {
	ID             string      `json:"id"`
	CreatedAt      time.Time   `json:"created_at"`
	VolumePath     string      `json:"volume_path"`
	RootPath       string      `json:"root_path"`
	TotalBytes     int64       `json:"total_bytes"`
	TotalAllocated int64       `json:"total_allocated"`
	TotalFiles     int64       `json:"total_files"`
	TotalDirs      int64       `json:"total_dirs"`
	DurationSecs   float64     `json:"duration_secs"`
	TopChildren    []ShareSize `json:"top_children,omitempty"`
}

// ScanProgress communicates real-time progress over SSE or polling
type ScanProgress struct {
	Active         bool    `json:"active"`
	CurrentPath    string  `json:"current_path"`
	ScannedFiles   int64   `json:"scanned_files"`
	ScannedDirs    int64   `json:"scanned_dirs"`
	ScannedBytes   int64   `json:"scanned_bytes"`
	ElapsedSeconds float64 `json:"elapsed_seconds"`
	ScanRate       int64   `json:"scan_rate"` // files per second
	Error          string  `json:"error,omitempty"`
	HasResult      bool    `json:"has_result"`
	SnapshotID     string  `json:"snapshot_id,omitempty"`
	EstimatedBytes int64   `json:"estimated_bytes,omitempty"` // expected total, from the previous scan of the same path or volume usage
}

// ChangedFile tracks additions, deletions, or modifications between scans
type ChangedFile struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Ext      string `json:"ext"`
	OldSize  int64  `json:"old_size"`
	NewSize  int64  `json:"new_size"`
	SizeDiff int64  `json:"size_diff"`
	OldMtime int64  `json:"old_mtime"`
	NewMtime int64  `json:"new_mtime"`
	Change   string `json:"change"` // "created", "deleted", "modified"
}

// ChangedDirectory tracks growing or shrinking directory branches
type ChangedDirectory struct {
	Path     string `json:"path"`
	OldSize  int64  `json:"old_size"`
	NewSize  int64  `json:"new_size"`
	SizeDiff int64  `json:"size_diff"`
	OldFiles int64  `json:"old_files"`
	NewFiles int64  `json:"new_files"`
}

// ComparisonResult represents a full diff between two historical scans
type ComparisonResult struct {
	BaseSnapshotID     string             `json:"base_snapshot_id"`
	BaseCreatedAt      time.Time          `json:"base_created_at"`
	TargetSnapshotID   string             `json:"target_snapshot_id"`
	TargetCreatedAt    time.Time          `json:"target_created_at"`
	Path               string             `json:"path"`
	NetBytesDiff       int64              `json:"net_bytes_diff"`
	NetFilesDiff       int64              `json:"net_files_diff"`
	CreatedCount       int64              `json:"created_count"`
	DeletedCount       int64              `json:"deleted_count"`
	ModifiedCount      int64              `json:"modified_count"`
	GrowingCount       int64              `json:"growing_count"`
	ShrinkingCount     int64              `json:"shrinking_count"`
	CreatedFiles       []ChangedFile      `json:"created_files"`
	DeletedFiles       []ChangedFile      `json:"deleted_files"`
	ModifiedFiles      []ChangedFile      `json:"modified_files"`
	GrowingDirectories []ChangedDirectory `json:"growing_directories"`
	ShrinkingDirs      []ChangedDirectory `json:"shrinking_directories"`
}

// DuplicateFile describes one file copy inside a duplicate content group.
type DuplicateFile struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Mtime int64  `json:"mtime"`
}

// DuplicateGroup lists files that share identical size and SHA-256 content on distinct inodes.
type DuplicateGroup struct {
	Hash             string          `json:"hash"`
	Size             int64           `json:"size"`
	ReclaimableBytes int64           `json:"reclaimable_bytes"`
	Files            []DuplicateFile `json:"files"`
}

// DuplicateReport summarizes an on-demand duplicate content scan over a snapshot tree.
type DuplicateReport struct {
	SnapshotID          string           `json:"snapshot_id"`
	RootPath            string           `json:"root_path"`
	MinSizeBytes        int64            `json:"min_size_bytes"`
	GroupsCount         int              `json:"groups_count"`
	DuplicateFilesCount int              `json:"duplicate_files_count"`
	ReclaimableBytes    int64            `json:"reclaimable_bytes"`
	FilesExamined       int              `json:"files_examined"`
	FilesHashed         int              `json:"files_hashed"`
	DurationSecs        float64          `json:"duration_secs"`
	Groups              []DuplicateGroup `json:"groups"`
}

// AlertConfig controls webhook notifications after scheduled scans.
type AlertConfig struct {
	WebhookURL             string `json:"webhook_url,omitempty"`
	VolumePercentThreshold int    `json:"volume_percent_threshold"` // 0 = disabled
	GrowthGBThreshold      int    `json:"growth_gb_threshold"`      // 0 = disabled
}

// AppSettings stores user preferences and retention policy
type AppSettings struct {
	RetentionDays   int         `json:"retention_days"`
	MaxSnapshots    int         `json:"max_snapshots"`
	Theme           string      `json:"theme"`            // "dark" or "light"
	TreemapShading  string      `json:"treemap_shading"`  // "cushion" or "flat"
	TreemapColorBy  string      `json:"treemap_color_by"` // "extension", "folder", "depth"
	MinRectSize     int         `json:"min_rect_size"`    // minimum pixel area
	SkipSnapshots   bool        `json:"skip_snapshots"`   // skip Synology Btrfs #snapshot/@sharesnap
	OneFilesystem   bool        `json:"one_filesystem"`   // do not cross mount boundaries
	ExcludePatterns []string    `json:"exclude_patterns,omitempty"`
	Alerts          AlertConfig `json:"alerts"`
}

// DefaultSettings returns baseline configuration values
func DefaultSettings() AppSettings {
	return AppSettings{
		RetentionDays:   30,
		MaxSnapshots:    25,
		Theme:           "dark",
		TreemapShading:  "cushion",
		TreemapColorBy:  "extension",
		MinRectSize:     4,
		SkipSnapshots:   true,
		OneFilesystem:   true,
		ExcludePatterns: []string{},
		Alerts:          AlertConfig{},
	}
}

// ScanOptions configures filesystem traversal behavior
type ScanOptions struct {
	SkipSnapshots   bool     `json:"skip_snapshots"`
	OneFilesystem   bool     `json:"one_filesystem"`
	ExcludePatterns []string `json:"exclude_patterns,omitempty"`
	EstimatedBytes  int64    `json:"-"` // progress hint only; does not affect traversal
}
