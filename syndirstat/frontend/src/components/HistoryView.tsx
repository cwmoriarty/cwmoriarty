import React, { useState, useEffect, useCallback } from 'react';
import { ArrowRight, History, Trash2 } from 'lucide-react';
import { SnapshotSummary, ComparisonResult } from '../types';
import { fetchHistory, compareSnapshots, deleteSnapshot, formatBytes } from '../api/client';

interface HistoryViewProps {
  onLoadSnapshot: (id: string) => void;
  latestSnapshotId?: string;
}

type DiffSection = 'growing' | 'shrinking' | 'created' | 'deleted' | 'modified';

export const HistoryView: React.FC<HistoryViewProps> = ({ onLoadSnapshot, latestSnapshotId }) => {
  const [snapshots, setSnapshots] = useState<SnapshotSummary[]>([]);
  const [baseId, setBaseId] = useState<string>('');
  const [targetId, setTargetId] = useState<string>('');
  const [comparison, setComparison] = useState<ComparisonResult | null>(null);
  const [diffTab, setDiffTab] = useState<DiffSection>('growing');
  const [loading, setLoading] = useState(false);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadList = useCallback(async () => {
    try {
      const list = await fetchHistory(100);
      setSnapshots(list);
      if (list.length >= 2) {
        setBaseId((prev) => (prev && list.some((s) => s.id === prev) ? prev : list[1].id));
        setTargetId((prev) => (prev && list.some((s) => s.id === prev) ? prev : list[0].id));
      }
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Failed to load history');
    }
  }, []);

  useEffect(() => {
    loadList();
  }, [loadList, latestSnapshotId]);

  const handleCompare = async () => {
    if (!baseId || !targetId) return;
    setLoading(true);
    setError(null);
    try {
      const res = await compareSnapshots(baseId, targetId);
      setComparison(res);
      setDiffTab('growing');
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Comparison failed');
    } finally {
      setLoading(false);
    }
  };

  const handleDelete = async (id: string) => {
    setError(null);
    try {
      await deleteSnapshot(id);
      setConfirmDeleteId(null);
      if (comparison?.base_snapshot_id === id || comparison?.target_snapshot_id === id) {
        setComparison(null);
      }
      await loadList();
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Delete failed');
    }
  };

  const baseSnap = snapshots.find((s) => s.id === baseId);
  const targetSnap = snapshots.find((s) => s.id === targetId);
  const differentRoots = Boolean(baseSnap && targetSnap && baseSnap.root_path !== targetSnap.root_path);

  const growingDirs = comparison?.growing_directories || [];
  const shrinkingDirs = comparison?.shrinking_directories || [];
  const createdFiles = comparison?.created_files || [];
  const deletedFiles = comparison?.deleted_files || [];
  const modifiedFiles = comparison?.modified_files || [];

  return (
    <div className="history-container">
      <div className="panel-box">
        <h3>Compare snapshots</h3>
        <p className="text-secondary" style={{ marginBottom: '12px' }}>
          Select an older baseline and a newer target snapshot to inspect directory growth and file changes.
        </p>

        <div className="compare-controls">
          <div className="control-col">
            <label htmlFor="base-snap-select">Base (older)</label>
            <select
              id="base-snap-select"
              className="dsm-select"
              value={baseId}
              onChange={(e) => setBaseId(e.target.value)}
            >
              <option value="">Choose baseline</option>
              {snapshots.map((s) => (
                <option key={s.id} value={s.id}>
                  {new Date(s.created_at).toLocaleString()} · {s.root_path} ({formatBytes(s.total_bytes)})
                </option>
              ))}
            </select>
          </div>

          <div className="control-col">
            <label htmlFor="target-snap-select">Target (newer)</label>
            <select
              id="target-snap-select"
              className="dsm-select"
              value={targetId}
              onChange={(e) => setTargetId(e.target.value)}
            >
              <option value="">Choose target</option>
              {snapshots.map((s) => (
                <option key={s.id} value={s.id}>
                  {new Date(s.created_at).toLocaleString()} · {s.root_path} ({formatBytes(s.total_bytes)})
                </option>
              ))}
            </select>
          </div>

          <button
            type="button"
            className="dsm-btn dsm-btn-primary"
            disabled={!baseId || !targetId || baseId === targetId || loading}
            onClick={handleCompare}
          >
            <span>{loading ? 'Comparing' : 'Compare'}</span>
            <ArrowRight size={14} strokeWidth={1.5} />
          </button>
        </div>

        {differentRoots && (
          <div className="error-banner" style={{ background: 'var(--accent-subtle)', color: 'var(--accent)' }}>
            Selected snapshots have different root paths ({baseSnap?.root_path} vs {targetSnap?.root_path}). Every unmatched file will appear as added or removed.
          </div>
        )}

        {error && <div className="error-banner">{error}</div>}
      </div>

      {comparison && (
        <div className="panel-box">
          <h3>Comparison results</h3>
          <div className="diff-stats-strip">
            <div className="diff-stat-item">
              <span>Net byte delta</span>
              <strong className={comparison.net_bytes_diff > 0 ? 'text-danger' : 'text-positive'}>
                {comparison.net_bytes_diff > 0 ? '+' : ''}
                {formatBytes(comparison.net_bytes_diff)}
              </strong>
            </div>
            <div className="diff-stat-item">
              <span>Net file delta</span>
              <strong>
                {comparison.net_files_diff > 0 ? `+${comparison.net_files_diff.toLocaleString()}` : comparison.net_files_diff.toLocaleString()}
              </strong>
            </div>
            <div className="diff-stat-item">
              <span>Created files</span>
              <strong className="text-accent">{createdFiles.length.toLocaleString()}</strong>
            </div>
            <div className="diff-stat-item">
              <span>Deleted files</span>
              <strong className="text-warn">{deletedFiles.length.toLocaleString()}</strong>
            </div>
            <div className="diff-stat-item">
              <span>Modified files</span>
              <strong>{modifiedFiles.length.toLocaleString()}</strong>
            </div>
          </div>

          <div className="sub-tabs" role="tablist">
            <button
              type="button"
              className={`tab-btn ${diffTab === 'growing' ? 'active' : ''}`}
              onClick={() => setDiffTab('growing')}
            >
              Growing dirs ({growingDirs.length})
            </button>
            <button
              type="button"
              className={`tab-btn ${diffTab === 'shrinking' ? 'active' : ''}`}
              onClick={() => setDiffTab('shrinking')}
            >
              Shrinking dirs ({shrinkingDirs.length})
            </button>
            <button
              type="button"
              className={`tab-btn ${diffTab === 'created' ? 'active' : ''}`}
              onClick={() => setDiffTab('created')}
            >
              Created files ({createdFiles.length})
            </button>
            <button
              type="button"
              className={`tab-btn ${diffTab === 'deleted' ? 'active' : ''}`}
              onClick={() => setDiffTab('deleted')}
            >
              Deleted files ({deletedFiles.length})
            </button>
            <button
              type="button"
              className={`tab-btn ${diffTab === 'modified' ? 'active' : ''}`}
              onClick={() => setDiffTab('modified')}
            >
              Modified files ({modifiedFiles.length})
            </button>
          </div>

          {(diffTab === 'growing' || diffTab === 'shrinking') && (
            <div className="table-scroll-wrapper" style={{ maxHeight: '320px' }}>
              <table className="dsm-table">
                <thead>
                  <tr>
                    <th>Directory path</th>
                    <th style={{ width: '120px' }} className="num">Base size</th>
                    <th style={{ width: '120px' }} className="num">Target size</th>
                    <th style={{ width: '120px' }} className="num">Delta</th>
                  </tr>
                </thead>
                <tbody>
                  {(diffTab === 'growing' ? growingDirs : shrinkingDirs).slice(0, 100).map((d) => (
                    <tr key={d.path}>
                      <td className="mono">{d.path}</td>
                      <td className="num tabular">{formatBytes(d.old_size)}</td>
                      <td className="num tabular">{formatBytes(d.new_size)}</td>
                      <td className={`num tabular ${d.size_diff > 0 ? 'text-danger' : 'text-positive'}`}>
                        {d.size_diff > 0 ? '+' : ''}
                        {formatBytes(d.size_diff)}
                      </td>
                    </tr>
                  ))}
                  {(diffTab === 'growing' ? growingDirs : shrinkingDirs).length === 0 && (
                    <tr>
                      <td colSpan={4} className="text-muted">No directory size changes in this category.</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          )}

          {(diffTab === 'created' || diffTab === 'deleted' || diffTab === 'modified') && (
            <div className="table-scroll-wrapper" style={{ maxHeight: '320px' }}>
              <table className="dsm-table">
                <thead>
                  <tr>
                    <th>File name</th>
                    <th>Path</th>
                    <th style={{ width: '96px' }}>Type</th>
                    <th style={{ width: '112px' }} className="num">Old size</th>
                    <th style={{ width: '112px' }} className="num">New size</th>
                    <th style={{ width: '112px' }} className="num">Delta</th>
                  </tr>
                </thead>
                <tbody>
                  {(diffTab === 'created'
                    ? createdFiles
                    : diffTab === 'deleted'
                      ? deletedFiles
                      : modifiedFiles
                  )
                    .slice(0, 150)
                    .map((f) => (
                      <tr key={f.path}>
                        <td>{f.name}</td>
                        <td className="mono text-muted">{f.path}</td>
                        <td className="mono">{f.ext || '—'}</td>
                        <td className="num tabular text-muted">{formatBytes(f.old_size)}</td>
                        <td className="num tabular">{formatBytes(f.new_size)}</td>
                        <td className={`num tabular ${f.size_diff > 0 ? 'text-danger' : f.size_diff < 0 ? 'text-positive' : 'text-muted'}`}>
                          {f.size_diff > 0 ? '+' : ''}
                          {formatBytes(f.size_diff)}
                        </td>
                      </tr>
                    ))}
                  {(diffTab === 'created'
                    ? createdFiles
                    : diffTab === 'deleted'
                      ? deletedFiles
                      : modifiedFiles
                  ).length === 0 && (
                    <tr>
                      <td colSpan={6} className="text-muted">No files in this category.</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      <div className="panel-box">
        <h3>Saved snapshots</h3>
        {snapshots.length === 0 ? (
          <div className="empty-state" style={{ minHeight: '140px' }}>
            <History size={24} strokeWidth={1.5} />
            <div className="empty-state-desc">No persisted snapshots yet. Run a scan to record history.</div>
          </div>
        ) : (
          <div tabIndex={0} role="region" aria-label="Historical snapshots" className="table-scroll-wrapper">
            <table className="dsm-table">
              <thead>
                <tr>
                  <th>Captured</th>
                  <th>Root path</th>
                  <th style={{ width: '104px' }} className="num">Logical</th>
                  <th style={{ width: '104px' }} className="num">Allocated</th>
                  <th style={{ width: '88px' }} className="num">Files</th>
                  <th style={{ width: '80px' }} className="num">Duration</th>
                  <th style={{ width: '180px' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {snapshots.map((s) => (
                  <tr key={s.id}>
                    <td className="tabular">{new Date(s.created_at).toLocaleString()}</td>
                    <td className="mono">{s.root_path}</td>
                    <td className="num tabular">{formatBytes(s.total_bytes)}</td>
                    <td className="num tabular text-muted">{formatBytes(s.total_allocated)}</td>
                    <td className="num tabular">{s.total_files.toLocaleString()}</td>
                    <td className="num tabular">{s.duration_secs.toFixed(1)}s</td>
                    <td>
                      <div style={{ display: 'flex', gap: '6px' }}>
                        <button
                          type="button"
                          className="dsm-btn dsm-btn-sm"
                          onClick={() => onLoadSnapshot(s.id)}
                        >
                          Load
                        </button>
                        {confirmDeleteId === s.id ? (
                          <>
                            <button
                              type="button"
                              className="dsm-btn dsm-btn-sm dsm-btn-danger"
                              onClick={() => handleDelete(s.id)}
                            >
                              Confirm
                            </button>
                            <button
                              type="button"
                              className="dsm-btn dsm-btn-sm"
                              onClick={() => setConfirmDeleteId(null)}
                            >
                              Cancel
                            </button>
                          </>
                        ) : (
                          <button
                            type="button"
                            className="dsm-btn dsm-btn-sm"
                            onClick={() => setConfirmDeleteId(s.id)}
                            aria-label={`Delete snapshot from ${new Date(s.created_at).toLocaleString()}`}
                          >
                            <Trash2 size={13} strokeWidth={1.5} />
                            <span>Delete</span>
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
};
