export interface SharedFolder {
  name: string;
  path: string;
  is_recycle: boolean;
}

export interface VolumeInfo {
  id: string;
  name: string;
  mount_path: string;
  total_bytes: number;
  used_bytes: number;
  free_bytes: number;
  percent_used: number;
  filesystem_type: string;
  is_synology: boolean;
  shares?: SharedFolder[];
}

export interface FileNode {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  allocated?: number;
  mtime: number;
  ext?: string;
  files?: number;
  dirs?: number;
  children?: FileNode[];
  is_recycle?: boolean;
  is_syno_meta?: boolean;
  is_aggregate?: boolean;
  error?: string;
}

export interface ExtensionStat {
  ext: string;
  size: number;
  allocated: number;
  count: number;
  percentage: number;
}

export interface AccessError {
  path: string;
  error: string;
}

export interface BtrfsInfo {
  is_btrfs: boolean;
  mount_point?: string;
  mount_options?: string;
  compression?: string;
  subvolume?: string;
  unaccounted_gap?: number;
}

export interface ScanSnapshot {
  id: string;
  created_at: string;
  volume_path: string;
  root_path: string;
  total_bytes: number;
  total_allocated: number;
  total_files: number;
  total_dirs: number;
  duration_secs: number;
  recycle_bytes?: number;
  syno_meta_bytes?: number;
  hardlink_saved_bytes?: number;
  inaccessible_dirs?: number;
  access_errors?: AccessError[];
  root?: FileNode;
  extensions?: ExtensionStat[];
  volume_info?: VolumeInfo;
  btrfs_info?: BtrfsInfo;
}

export interface ScanSchedule {
  id: string;
  path: string;
  frequency: 'hourly' | 'daily' | 'weekly';
  hour: number;
  minute: number;
  weekday: number;
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  last_status?: string;
  last_error?: string;
  created_at: string;
}

export interface ShareSize {
  name: string;
  size: number;
  allocated: number;
}

export interface SnapshotSummary {
  id: string;
  created_at: string;
  volume_path: string;
  root_path: string;
  total_bytes: number;
  total_allocated: number;
  total_files: number;
  total_dirs: number;
  duration_secs: number;
  top_children?: ShareSize[];
}

export interface ScanProgress {
  active: boolean;
  current_path: string;
  scanned_files: number;
  scanned_dirs: number;
  scanned_bytes: number;
  elapsed_seconds: number;
  scan_rate: number;
  error?: string;
  has_result: boolean;
  snapshot_id?: string;
  estimated_bytes?: number;
}

export interface ChangedFile {
  path: string;
  name: string;
  ext: string;
  old_size: number;
  new_size: number;
  size_diff: number;
  old_mtime: number;
  new_mtime: number;
  change: 'created' | 'deleted' | 'modified';
}

export interface ChangedDirectory {
  path: string;
  old_size: number;
  new_size: number;
  size_diff: number;
  old_files: number;
  new_files: number;
}

export interface ComparisonResult {
  base_snapshot_id: string;
  base_created_at: string;
  target_snapshot_id: string;
  target_created_at: string;
  path: string;
  net_bytes_diff: number;
  net_files_diff: number;
  created_count?: number;
  deleted_count?: number;
  modified_count?: number;
  growing_count?: number;
  shrinking_count?: number;
  created_files: ChangedFile[];
  deleted_files: ChangedFile[];
  modified_files: ChangedFile[];
  growing_directories: ChangedDirectory[];
  shrinking_directories: ChangedDirectory[];
}

export interface DuplicateFile {
  path: string;
  name: string;
  mtime: number;
}

export interface DuplicateGroup {
  hash: string;
  size: number;
  reclaimable_bytes: number;
  files: DuplicateFile[];
}

export interface DuplicateReport {
  snapshot_id: string;
  root_path: string;
  min_size_bytes: number;
  groups_count: number;
  duplicate_files_count: number;
  reclaimable_bytes: number;
  files_examined: number;
  files_hashed: number;
  duration_secs: number;
  groups: DuplicateGroup[];
}

export interface AlertConfig {
  webhook_url?: string;
  volume_percent_threshold: number;
  growth_gb_threshold: number;
}

export interface AppSettings {
  retention_days: number;
  max_snapshots: number;
  theme: 'dark' | 'light';
  treemap_shading: 'cushion' | 'flat';
  treemap_color_by: 'extension' | 'folder' | 'depth';
  min_rect_size: number;
  skip_snapshots: boolean;
  one_filesystem: boolean;
  exclude_patterns?: string[];
  alerts?: AlertConfig;
}

export type ViewTab =
  | 'overview'
  | 'treemap'
  | 'directories'
  | 'files'
  | 'duplicates'
  | 'filetypes'
  | 'history'
  | 'settings';

export interface AuthStatus {
  enabled: boolean;
  authenticated: boolean;
}
