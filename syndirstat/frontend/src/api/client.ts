import {
  AppSettings,
  ComparisonResult,
  ScanProgress,
  ScanSchedule,
  ScanSnapshot,
  SnapshotSummary,
  VolumeInfo,
} from '../types';

export async function fetchVolumes(): Promise<VolumeInfo[]> {
  const res = await fetch('/api/volumes');
  if (!res.ok) throw new Error('Failed to load volumes');
  const data = await res.json();
  return data.volumes || [];
}

export async function startScan(
  path: string,
  options?: { skip_snapshots?: boolean; one_filesystem?: boolean },
): Promise<void> {
  const res = await fetch('/api/scan', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path, ...options }),
  });
  const data = await res.json();
  if (!res.ok || !data.success) {
    throw new Error(data.error || 'Failed to start scan');
  }
}

export async function cancelScan(): Promise<void> {
  const res = await fetch('/api/scan/cancel', { method: 'POST' });
  if (!res.ok) throw new Error('Failed to cancel scan');
}

export async function fetchLatestSnapshot(): Promise<ScanSnapshot> {
  const res = await fetch('/api/scan/latest');
  if (!res.ok) {
    throw new Error('No scan result available');
  }
  return res.json();
}

export async function fetchHistory(limit = 100): Promise<SnapshotSummary[]> {
  const res = await fetch(`/api/history?limit=${limit}`);
  if (!res.ok) throw new Error('Failed to load history');
  const data = await res.json();
  return data.snapshots || [];
}

export async function fetchSnapshotById(id: string): Promise<ScanSnapshot> {
  const res = await fetch(`/api/history/${encodeURIComponent(id)}`);
  if (!res.ok) throw new Error('Snapshot not found');
  return res.json();
}

export async function deleteSnapshot(id: string): Promise<void> {
  const res = await fetch(`/api/history/${encodeURIComponent(id)}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete snapshot');
}

export async function compareSnapshots(baseId: string, targetId: string): Promise<ComparisonResult> {
  const res = await fetch('/api/history/compare', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ base_id: baseId, target_id: targetId }),
  });
  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    throw new Error(err.error || 'Comparison failed');
  }
  return res.json();
}

export async function pruneHistory(
  retention_days?: number,
  max_snapshots?: number,
): Promise<number> {
  const res = await fetch('/api/history/prune', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ retention_days, max_snapshots }),
  });
  if (!res.ok) throw new Error('Failed to prune snapshots');
  const data = await res.json();
  return data.deleted ?? 0;
}

export async function fetchSettings(): Promise<AppSettings> {
  const res = await fetch('/api/settings');
  if (!res.ok) throw new Error('Failed to load settings');
  return res.json();
}

export async function saveSettings(settings: AppSettings): Promise<AppSettings> {
  const res = await fetch('/api/settings', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(settings),
  });
  if (!res.ok) throw new Error('Failed to save settings');
  const data = await res.json();
  return data.settings || settings;
}

export async function fetchSchedules(): Promise<ScanSchedule[]> {
  const res = await fetch('/api/schedules');
  if (!res.ok) throw new Error('Failed to load schedules');
  const data = await res.json();
  return data.schedules || [];
}

export async function saveSchedule(
  sched: Omit<ScanSchedule, 'id' | 'created_at'> & { id?: string },
): Promise<ScanSchedule> {
  const res = await fetch('/api/schedules', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(sched),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.success) {
    throw new Error(data.error || 'Failed to save schedule');
  }
  return data.schedule;
}

export async function deleteSchedule(id: string): Promise<void> {
  const res = await fetch(`/api/schedules/${encodeURIComponent(id)}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete schedule');
}

export async function runScheduleNow(id: string): Promise<void> {
  const res = await fetch(`/api/schedules/${encodeURIComponent(id)}/run`, { method: 'POST' });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.success) {
    throw new Error(data.error || 'Failed to run schedule');
  }
}

export function getExportUrl(format: 'csv' | 'json', snapshotId?: string): string {
  const params = new URLSearchParams({ format });
  if (snapshotId) params.set('id', snapshotId);
  return `/api/export?${params.toString()}`;
}

export function subscribeScanEvents(onProgress: (p: ScanProgress) => void): () => void {
  const es = new EventSource('/api/scan/events');
  es.onmessage = (event) => {
    try {
      const p: ScanProgress = JSON.parse(event.data);
      onProgress(p);
    } catch {
      // Ignore malformed SSE payload
    }
  };
  return () => es.close();
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes === 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const abs = Math.abs(bytes);
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(abs) / Math.log(k)));
  const val = abs / Math.pow(k, i);
  const sign = bytes < 0 ? '-' : '';
  const formatted = i === 0 ? String(Math.round(val)) : val < 10 ? val.toFixed(2) : val < 100 ? val.toFixed(1) : String(Math.round(val));
  return `${sign}${formatted} ${sizes[i]}`;
}

export function findMatchingVolume(volumes: VolumeInfo[], path: string): VolumeInfo | undefined {
  if (!volumes.length) return undefined;
  const normalized = path.trim() || '/';
  let best: VolumeInfo | undefined;
  let bestLen = -1;
  for (const v of volumes) {
    const mp = v.mount_path;
    const isMatch =
      normalized === mp ||
      mp === '/' ||
      normalized.startsWith(mp.endsWith('/') ? mp : `${mp}/`);
    if (isMatch && mp.length > bestLen) {
      bestLen = mp.length;
      best = v;
    }
  }
  return best || volumes[0];
}

// Deterministic extension color palette shared across TreemapView and FileTypes
export function getExtensionColor(ext?: string): string {
  const normalized = (ext || '').toLowerCase();
  const map: Record<string, string> = {
    '.mp4': '#d94885', '.mkv': '#e85d99', '.avi': '#cf3e7a', '.mov': '#e66ba0',
    '.wmv': '#d9484d', '.flv': '#d94885', '.m2ts': '#e66ba0', '.webm': '#c94c87',
    '.mp3': '#8f7ae6', '.flac': '#6e5bd4', '.wav': '#7c68dc', '.m4a': '#8f7ae6', '.aac': '#7c68dc',
    '.zip': '#2aa885', '.rar': '#3cb896', '.7z': '#269e8e', '.tar': '#2aa885',
    '.gz': '#3cb896', '.xz': '#2aa885', '.zst': '#2aa885', '.iso': '#208f75',
    '.vmdk': '#d46b48', '.qcow2': '#c45143', '.img': '#de7959', '.dmg': '#c45143',
    '.jpg': '#2b9eb3', '.jpeg': '#2b9eb3', '.png': '#4eb5c9', '.webp': '#38a7bd', '.heic': '#2b9eb3',
    '.pdf': '#d9a441', '.docx': '#dfb058', '.xlsx': '#cca138', '.txt': '#d4ae50', '.md': '#c9a653',
    '.go': '#2589ff', '.js': '#d9a441', '.ts': '#2b9eb3', '.tsx': '#2589ff', '.py': '#3cb896',
    '.html': '#d46b48', '.json': '#cca138', '.css': '#8f7ae6',
    '.db': '#6b7280', '.sqlite': '#8e96a3', '.log': '#767f8c',
    '[folder]': '#3c424d', '[no extension]': '#737882',
  };
  if (map[normalized]) return map[normalized];

  let h = 0;
  for (let i = 0; i < normalized.length; i++) {
    h = (h << 5) - h + normalized.charCodeAt(i);
    h |= 0;
  }
  return `hsl(${Math.abs(h) % 360}, 52%, 48%)`;
}
