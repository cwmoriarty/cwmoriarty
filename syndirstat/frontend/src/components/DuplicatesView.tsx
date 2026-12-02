import React, { useState, useMemo, useEffect } from 'react';
import { Check, Copy, Search } from 'lucide-react';
import { DuplicateReport } from '../types';
import { findDuplicates, formatBytes } from '../api/client';

interface DuplicatesViewProps {
  snapshotId?: string;
  rootPath?: string;
}

const SIZE_OPTIONS = [
  { label: 'Any (> 0 B)', bytes: 1 },
  { label: 'Over 100 KB', bytes: 100 * 1024 },
  { label: 'Over 1 MB', bytes: 1024 * 1024 },
  { label: 'Over 10 MB', bytes: 10 * 1024 * 1024 },
  { label: 'Over 100 MB', bytes: 100 * 1024 * 1024 },
];

export const DuplicatesView: React.FC<DuplicatesViewProps> = ({ snapshotId, rootPath }) => {
  const [minSizeBytes, setMinSizeBytes] = useState<number>(1024 * 1024);
  const [report, setReport] = useState<DuplicateReport | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [filterText, setFilterText] = useState('');
  const [copiedPath, setCopiedPath] = useState<string | null>(null);

  // Clear stale results when switching to a different snapshot
  useEffect(() => {
    setReport(null);
    setError(null);
  }, [snapshotId]);

  const handleRun = async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await findDuplicates(minSizeBytes, snapshotId);
      setReport(res);
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Duplicate scan failed');
    } finally {
      setLoading(false);
    }
  };

  const handleCopyPath = (path: string) => {
    navigator.clipboard?.writeText(path).then(() => {
      setCopiedPath(path);
      setTimeout(() => setCopiedPath((prev) => (prev === path ? null : prev)), 1500);
    });
  };

  const visibleGroups = useMemo(() => {
    if (!report) return [];
    const q = filterText.trim().toLowerCase();
    if (!q) return report.groups;
    return report.groups.filter((g) =>
      g.files.some((f) => f.name.toLowerCase().includes(q) || f.path.toLowerCase().includes(q)),
    );
  }, [report, filterText]);

  if (!snapshotId) {
    return (
      <div className="empty-state">
        <Copy size={28} strokeWidth={1.5} aria-hidden="true" />
        <div className="empty-state-title">No scan loaded</div>
        <div className="empty-state-desc">
          Run a scan first, then search for identical multi-copy files by exact size and SHA-256 hash.
        </div>
      </div>
    );
  }

  return (
    <div className="table-view-container">
      <div className="table-filter-bar">
        <select
          className="dsm-select"
          aria-label="Minimum duplicate file size"
          value={minSizeBytes}
          onChange={(e) => setMinSizeBytes(Number(e.target.value))}
          disabled={loading}
        >
          {SIZE_OPTIONS.map((opt) => (
            <option key={opt.bytes} value={opt.bytes}>
              {opt.label}
            </option>
          ))}
        </select>

        <button
          type="button"
          className="dsm-btn dsm-btn-primary"
          onClick={handleRun}
          disabled={loading}
        >
          <Search size={14} strokeWidth={1.75} aria-hidden="true" />
          <span>{loading ? 'Hashing candidates' : 'Find duplicates'}</span>
        </button>

        {report && (
          <>
            <input
              type="search"
              data-view-search
              className="dsm-input"
              placeholder="Filter duplicate paths"
              aria-label="Filter duplicate paths"
              value={filterText}
              onChange={(e) => setFilterText(e.target.value)}
            />
            <span className="text-muted tabular" style={{ fontSize: '12px' }}>
              {visibleGroups.length.toLocaleString()} {visibleGroups.length === 1 ? 'group' : 'groups'} ·{' '}
              {report.duration_secs.toFixed(2)}s
            </span>
          </>
        )}
      </div>

      <div className="history-container">
        {error && <div className="error-banner" role="alert">{error}</div>}

        {!report && !loading && (
          <div className="panel-box">
            <h3>Find duplicate files</h3>
            <p className="text-secondary" style={{ maxWidth: '640px' }}>
              Groups files under <span className="mono">{rootPath}</span> by exact byte size, skips hardlinks sharing the
              same disk inode, and verifies collisions with SHA-256. No files are modified or deleted.
            </p>
          </div>
        )}

        {report && (
          <>
            <div className="diff-stats-strip" style={{ marginBottom: 0 }}>
              <div className="diff-stat-item">
                <span>Reclaimable space</span>
                <strong className={report.reclaimable_bytes > 0 ? 'text-warn' : 'text-positive'}>
                  {formatBytes(report.reclaimable_bytes)}
                </strong>
              </div>
              <div className="diff-stat-item">
                <span>Duplicate groups</span>
                <strong>{report.groups_count.toLocaleString()}</strong>
              </div>
              <div className="diff-stat-item">
                <span>Redundant copies</span>
                <strong>{report.duplicate_files_count.toLocaleString()}</strong>
              </div>
              <div className="diff-stat-item">
                <span>Files examined</span>
                <strong>{report.files_examined.toLocaleString()}</strong>
              </div>
              <div className="diff-stat-item">
                <span>Candidates hashed</span>
                <strong>{report.files_hashed.toLocaleString()}</strong>
              </div>
            </div>

            {visibleGroups.length === 0 ? (
              <div className="panel-box">
                <p className="text-secondary">
                  {report.groups_count === 0
                    ? 'No duplicate files found at or above the selected size threshold.'
                    : 'No duplicate groups match the current filter.'}
                </p>
              </div>
            ) : (
              <div className="dup-group-list">
                {visibleGroups.map((group) => (
                  <div key={group.hash} className="dup-group-card">
                    <div className="dup-group-head">
                      <div className="dup-group-meta">
                        <strong className="tabular">{formatBytes(group.size)} each</strong>
                        <span className="text-muted">·</span>
                        <span className="tabular text-secondary">{group.files.length} copies</span>
                        <span className="text-muted">·</span>
                        <span className="tabular text-warn">
                          {formatBytes(group.reclaimable_bytes)} reclaimable
                        </span>
                      </div>
                      <span className="mono text-muted" style={{ fontSize: '11px' }} title="SHA-256 prefix">
                        sha256:{group.hash}
                      </span>
                    </div>
                    <div className="dup-file-list">
                      {group.files.map((f) => (
                        <div key={f.path} className="dup-file-row">
                          <span className="mono dup-file-path" title={f.path}>{f.path}</span>
                          <span className="tabular text-muted" style={{ fontSize: '12px', flexShrink: 0 }}>
                            {f.mtime ? new Date(f.mtime * 1000).toLocaleDateString() : '—'}
                          </span>
                          <button
                            type="button"
                            className="dsm-btn dsm-btn-sm"
                            onClick={() => handleCopyPath(f.path)}
                            aria-label={`Copy path ${f.path}`}
                            title="Copy path"
                          >
                            {copiedPath === f.path ? <Check size={12} aria-hidden="true" /> : <Copy size={12} aria-hidden="true" />}
                            <span>{copiedPath === f.path ? 'Copied' : 'Copy'}</span>
                          </button>
                        </div>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
};
