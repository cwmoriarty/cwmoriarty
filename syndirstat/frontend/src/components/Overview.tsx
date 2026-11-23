import React from 'react';
import { ArrowRight, Download, FolderTree, Grid2x2 } from 'lucide-react';
import { ScanSnapshot, ViewTab, VolumeInfo } from '../types';
import { findMatchingVolume, formatBytes, getExportUrl } from '../api/client';

interface OverviewProps {
  snapshot: ScanSnapshot | null;
  volumes: VolumeInfo[];
  selectedPath: string;
  onNavigateTab: (tab: ViewTab) => void;
}

export const Overview: React.FC<OverviewProps> = ({
  snapshot,
  volumes,
  selectedPath,
  onNavigateTab,
}) => {
  const currentVol = findMatchingVolume(volumes, snapshot?.root_path || selectedPath) || snapshot?.volume_info;
  const volLabel = currentVol
    ? `${currentVol.name} · ${currentVol.mount_path}`
    : 'No volume detected';
  const fsLabel =
    currentVol?.filesystem_type && currentVol.filesystem_type !== 'unknown'
      ? currentVol.filesystem_type.toUpperCase()
      : 'Unknown';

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
          <div className="metric-sub">Free to unprivileged users</div>
        </div>

        <div className="metric-card">
          <div className="metric-title">Filesystem</div>
          <div className="metric-val">{fsLabel}</div>
          <div className="metric-sub">
            {currentVol?.is_synology ? 'Synology volume' : 'Local mount'}
          </div>
        </div>
      </div>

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
            <p className="text-secondary">
              No scan loaded yet. Choose a volume or folder path in the toolbar and click Scan.
            </p>
          )}
        </div>

        <div className="panel-box">
          <h3>Logical vs physical disk accounting</h3>
          <ul className="insight-list">
            <li>
              <strong>Hardlink deduplication:</strong> Shared inodes (such as media hardlinks or backup snapshots) are counted once in physical block allocation while preserving logical file sizes.
            </li>
            <li>
              <strong>Btrfs CoW and compression:</strong> Copy-on-write clones and transparent zstd/zlib compression reduce physical blocks relative to apparent file byte length.
            </li>
            <li>
              <strong>Snapshot isolation:</strong> Read-only <code>#snapshot</code> and <code>@sharesnap</code> trees are skipped by default so historical snapshots do not multiply reported usage.
            </li>
            <li>
              <strong>Recycle bins:</strong> Deleted SMB/AFP files often remain inside <code>#recycle</code> folders until purged in DSM Control Panel.
            </li>
          </ul>
        </div>
      </div>
    </div>
  );
};
