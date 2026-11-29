import React, { useState, useMemo } from 'react';
import {
  ArrowRight,
  ChevronDown,
  ChevronRight,
  Download,
  FolderTree,
  Grid2x2,
  Lock,
  Trash2,
} from 'lucide-react';
import { ScanSnapshot, ViewTab, VolumeInfo } from '../types';
import { findMatchingVolume, formatBytes, getExportUrl, getExtensionColor } from '../api/client';

interface OverviewProps {
  snapshot: ScanSnapshot | null;
  volumes: VolumeInfo[];
  selectedPath: string;
  onNavigateTab: (tab: ViewTab) => void;
  onInspectExtension: (ext: string) => void;
  onInspectDirectoriesFilter: (filter: string) => void;
  onScanPath: (path: string) => void;
  scanActive: boolean;
}

export const Overview: React.FC<OverviewProps> = ({
  snapshot,
  volumes,
  selectedPath,
  onNavigateTab,
  onInspectExtension,
  onInspectDirectoriesFilter,
  onScanPath,
  scanActive,
}) => {
  const [showAccessDetails, setShowAccessDetails] = useState(false);

  const currentVol =
    findMatchingVolume(volumes, snapshot?.root_path || selectedPath) || snapshot?.volume_info;
  const volLabel = currentVol
    ? `${currentVol.name} · ${currentVol.mount_path}`
    : 'No volume detected';
  const fsLabel =
    currentVol?.filesystem_type && currentVol.filesystem_type !== 'unknown'
      ? currentVol.filesystem_type.toUpperCase()
      : 'Unknown';

  // Top 6 extensions + "Other" for segmented distribution bar
  const distributionSegments = useMemo(() => {
    const exts = snapshot?.extensions || [];
    if (exts.length === 0) return [];
    const top = exts.slice(0, 6).map((e) => ({
      ext: e.ext,
      size: e.size,
      pct: e.percentage,
      color: getExtensionColor(e.ext),
      clickable: true,
    }));
    const otherPct = Math.max(0, 100 - top.reduce((acc, item) => acc + item.pct, 0));
    const otherSize = exts.slice(6).reduce((acc, item) => acc + item.size, 0);
    if (otherSize > 0 && otherPct >= 0.5) {
      top.push({
        ext: 'Other',
        size: otherSize,
        pct: otherPct,
        color: '#52525b',
        clickable: false,
      });
    }
    return top;
  }, [snapshot?.extensions]);

  const recycleBytes = snapshot?.recycle_bytes ?? 0;
  const synoMetaBytes = snapshot?.syno_meta_bytes ?? 0;
  const hardlinkSaved = snapshot?.hardlink_saved_bytes ?? 0;
  const inaccessibleDirs = snapshot?.inaccessible_dirs ?? 0;
  const btrfs = snapshot?.btrfs_info;

  return (
    <div className="overview-container">
      <div className="metrics-grid">
        <div className="metric-card">
          <div className="metric-title">Volume capacity</div>
          <div className="metric-val">{currentVol ? formatBytes(currentVol.total_bytes) : '—'}</div>
          <div className="metric-sub" title={volLabel}>
            {volLabel}
          </div>
        </div>

        <div className="metric-card">
          <div className="metric-title">Used volume space</div>
          <div className="metric-val text-accent">
            {currentVol ? formatBytes(currentVol.used_bytes) : '—'}
          </div>
          <div className="metric-sub tabular">
            {currentVol ? `${currentVol.percent_used.toFixed(1)}% of capacity` : '—'}
          </div>
        </div>

        <div className="metric-card">
          <div className="metric-title">Available space</div>
          <div className="metric-val text-positive">
            {currentVol ? formatBytes(currentVol.free_bytes) : '—'}
          </div>
          <div className="metric-sub">Free for new data</div>
        </div>

        <div className="metric-card">
          <div className="metric-title">Filesystem</div>
          <div className="metric-val">{fsLabel}</div>
          <div className="metric-sub">
            {btrfs?.is_btrfs && btrfs.compression && btrfs.compression !== 'none'
              ? `Compression: ${btrfs.compression}`
              : currentVol?.is_synology
                ? 'Synology volume'
                : 'Local mount'}
          </div>
        </div>
      </div>

      {distributionSegments.length > 0 && (
        <div className="panel-box">
          <h3>Storage composition by file type</h3>
          <div className="dist-bar-wrap">
            <div className="dist-bar-track" role="img" aria-label="Storage share by file extension">
              {distributionSegments.map((seg) => (
                <button
                  key={seg.ext}
                  type="button"
                  className="dist-bar-seg"
                  style={{ width: `${Math.max(1.2, seg.pct)}%`, backgroundColor: seg.color }}
                  title={`${seg.ext}: ${formatBytes(seg.size)} (${seg.pct.toFixed(1)}%)`}
                  onClick={() => seg.clickable && onInspectExtension(seg.ext)}
                />
              ))}
            </div>
            <div className="dist-legend">
              {distributionSegments.map((seg) => (
                <button
                  key={seg.ext}
                  type="button"
                  className="dist-legend-item"
                  onClick={() => seg.clickable && onInspectExtension(seg.ext)}
                >
                  <span className="color-dot" style={{ backgroundColor: seg.color }} />
                  <span className="mono">{seg.ext}</span>
                  <span className="tabular text-muted">{seg.pct.toFixed(1)}%</span>
                </button>
              ))}
            </div>
          </div>
        </div>
      )}

      <div className="overview-split">
        <div className="panel-box">
          <h3>Latest scan summary</h3>
          {snapshot ? (
            <>
              <div className="summary-list">
                <div className="summary-row">
                  <span>Scanned root</span>
                  <strong className="mono">{snapshot.root_path}</strong>
                </div>
                <div className="summary-row">
                  <span>Total files</span>
                  <strong className="tabular">{snapshot.total_files.toLocaleString()}</strong>
                </div>
                <div className="summary-row">
                  <span>Total directories</span>
                  <strong className="tabular">{snapshot.total_dirs.toLocaleString()}</strong>
                </div>
                <div className="summary-row">
                  <span>Logical file size</span>
                  <strong className="tabular">{formatBytes(snapshot.total_bytes)}</strong>
                </div>
                <div className="summary-row">
                  <span>Physical block allocation</span>
                  <strong className="tabular">{formatBytes(snapshot.total_allocated)}</strong>
                </div>
                <div className="summary-row">
                  <span>Scan duration</span>
                  <strong className="tabular">{snapshot.duration_secs.toFixed(2)}s</strong>
                </div>
                <div className="summary-row">
                  <span>Captured</span>
                  <strong className="tabular">{new Date(snapshot.created_at).toLocaleString()}</strong>
                </div>
              </div>

              <div className="summary-actions">
                <button
                  type="button"
                  className="dsm-btn dsm-btn-primary"
                  onClick={() => onNavigateTab('treemap')}
                >
                  <Grid2x2 size={15} strokeWidth={1.5} />
                  <span>Treemap</span>
                  <ArrowRight size={14} strokeWidth={1.5} />
                </button>
                <button
                  type="button"
                  className="dsm-btn"
                  onClick={() => onNavigateTab('directories')}
                >
                  <FolderTree size={15} strokeWidth={1.5} />
                  <span>Directories</span>
                </button>
                <a className="dsm-btn" href={getExportUrl('csv', snapshot.id)}>
                  <Download size={15} strokeWidth={1.5} />
                  <span>CSV</span>
                </a>
                <a className="dsm-btn" href={getExportUrl('json', snapshot.id)}>
                  <Download size={15} strokeWidth={1.5} />
                  <span>JSON</span>
                </a>
              </div>
            </>
          ) : (
            <div className="quick-start">
              <p className="text-secondary">
                Pick a volume or shared folder to map. Scans are read-only and run in the background.
              </p>
              <div className="quick-start-list">
                {volumes.flatMap((v) => [
                  { key: v.mount_path, label: v.name, path: v.mount_path, used: v.used_bytes, isVolume: true },
                  ...(v.shares || [])
                    .filter((sh) => !sh.is_recycle)
                    .slice(0, 8)
                    .map((sh) => ({ key: sh.path, label: sh.name, path: sh.path, used: 0, isVolume: false })),
                ]).map((item) => (
                  <div key={item.key} className={`quick-start-row ${item.isVolume ? '' : 'is-share'}`}>
                    <div className="quick-start-label">
                      <span>{item.label}</span>
                      <span className="mono text-muted">{item.path}</span>
                    </div>
                    {item.isVolume && item.used > 0 && (
                      <span className="tabular text-muted">{formatBytes(item.used)} used</span>
                    )}
                    <button
                      type="button"
                      className={`dsm-btn dsm-btn-sm ${item.isVolume ? 'dsm-btn-primary' : ''}`}
                      disabled={scanActive}
                      onClick={() => onScanPath(item.path)}
                    >
                      Scan
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>

        <div className="panel-box">
          <h3>NAS storage & Btrfs accounting</h3>
          {snapshot ? (
            <>
              <div className="summary-list">
                <div className="summary-row">
                  <span>Recycle bins (#recycle)</span>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                    <strong className={`tabular ${recycleBytes > 0 ? 'text-warn' : ''}`}>
                      {formatBytes(recycleBytes)}
                    </strong>
                    {recycleBytes > 0 && (
                      <button
                        type="button"
                        className="dsm-btn dsm-btn-sm"
                        onClick={() => onInspectDirectoriesFilter('#recycle')}
                      >
                        <Trash2 size={13} strokeWidth={1.5} />
                        <span>Inspect</span>
                      </button>
                    )}
                  </div>
                </div>
                <div className="summary-row">
                  <span>Synology metadata (@eaDir)</span>
                  <strong className="tabular">{formatBytes(synoMetaBytes)}</strong>
                </div>
                <div className="summary-row">
                  <span>Hardlink deduplication savings</span>
                  <strong className="tabular text-positive">{formatBytes(hardlinkSaved)}</strong>
                </div>
                {btrfs?.is_btrfs && (
                  <div className="summary-row">
                    <span>Btrfs mount options</span>
                    <strong className="mono" style={{ fontSize: '12px' }}>
                      {btrfs.compression || 'none'}
                      {btrfs.subvolume ? ` · ${btrfs.subvolume}` : ''}
                    </strong>
                  </div>
                )}
                {btrfs && (btrfs.unaccounted_gap ?? 0) > 0 && (
                  <div className="summary-row">
                    <span>Unaccounted volume space</span>
                    <strong className="tabular text-secondary">
                      {formatBytes(btrfs.unaccounted_gap || 0)}
                    </strong>
                  </div>
                )}
                <div className="summary-row">
                  <span>Inaccessible folders</span>
                  <strong className={`tabular ${inaccessibleDirs > 0 ? 'text-warn' : 'text-positive'}`}>
                    {inaccessibleDirs.toLocaleString()}
                  </strong>
                </div>
              </div>

              {inaccessibleDirs > 0 && (
                <div className="access-callout">
                  <div className="access-callout-header">
                    <span className="access-callout-title">
                      <Lock size={15} strokeWidth={1.5} />
                      <span>
                        {inaccessibleDirs} {inaccessibleDirs === 1 ? 'folder was' : 'folders were'} skipped due to permissions
                      </span>
                    </span>
                    <button
                      type="button"
                      className="dsm-btn dsm-btn-sm"
                      onClick={() => setShowAccessDetails((v) => !v)}
                    >
                      {showAccessDetails ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                      <span>{showAccessDetails ? 'Hide' : 'Details'}</span>
                    </button>
                  </div>
                  <p className="text-secondary" style={{ fontSize: '12px', marginTop: '6px' }}>
                    On Synology DSM 7, grant read-only access under Control Panel ➔ Shared Folder ➔ Edit ➔ Permissions ➔ System internal user ➔ <code>syn-dirstat</code>.
                  </p>
                  {showAccessDetails && snapshot.access_errors && snapshot.access_errors.length > 0 && (
                    <div className="access-error-list">
                      {snapshot.access_errors.map((ae) => (
                        <div key={ae.path}>{ae.path}</div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </>
          ) : (
            <ul className="insight-list">
              <li>
                <strong>Hardlink deduplication:</strong> Shared inodes are counted once in physical allocation while keeping apparent logical sizes intact.
              </li>
              <li>
                <strong>Btrfs CoW and compression:</strong> Copy-on-write clones and transparent zstd/zlib compression reduce physical blocks relative to logical bytes.
              </li>
              <li>
                <strong>Snapshot isolation:</strong> Read-only <code>#snapshot</code> and <code>@sharesnap</code> trees are skipped by default to avoid double-counting.
              </li>
            </ul>
          )}
        </div>
      </div>
    </div>
  );
};
