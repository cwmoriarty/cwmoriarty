import React, { useState, useMemo, useEffect } from 'react';
import { ArrowDown, ArrowUp, Check, Copy, FileText } from 'lucide-react';
import { FileNode } from '../types';
import { formatBytes, getExtensionColor } from '../api/client';

interface FileListProps {
  rootNode: FileNode | null;
  initialExt?: string;
}

type SortKey = 'name' | 'ext' | 'size' | 'allocated' | 'mtime';

export const FileList: React.FC<FileListProps> = ({ rootNode, initialExt }) => {
  const [filterText, setFilterText] = useState('');
  const [extFilter, setExtFilter] = useState(initialExt || '');
  const [minSizeMB, setMinSizeMB] = useState<number>(0);
  const [limit, setLimit] = useState(200);
  const [sortBy, setSortBy] = useState<SortKey>('size');
  const [sortAsc, setSortAsc] = useState(false);
  const [copiedPath, setCopiedPath] = useState<string | null>(null);

  useEffect(() => {
    if (initialExt !== undefined) {
      setExtFilter(initialExt);
      setLimit(200);
    }
  }, [initialExt]);

  const handleCopyPath = (path: string) => {
    navigator.clipboard?.writeText(path).then(() => {
      setCopiedPath(path);
      setTimeout(() => setCopiedPath((prev) => (prev === path ? null : prev)), 1500);
    });
  };

  const allFiles = useMemo(() => {
    if (!rootNode) return [];
    const list: FileNode[] = [];
    const collect = (n: FileNode) => {
      if (!n.is_dir) {
        list.push(n);
      } else if (n.children) {
        for (const c of n.children) collect(c);
      }
    };
    collect(rootNode);
    return list;
  }, [rootNode]);

  const { visibleFiles, totalMatches } = useMemo(() => {
    const minBytes = minSizeMB * 1024 * 1024;
    const normFilter = filterText.trim().toLowerCase();
    let normExt = extFilter.trim().toLowerCase();
    if (normExt && !normExt.startsWith('.') && normExt !== '[no extension]') {
      normExt = `.${normExt}`;
    }

    const matched = allFiles.filter((f) => {
      if (f.size < minBytes) return false;
      if (normExt && (f.ext || '[no extension]').toLowerCase() !== normExt) return false;
      if (normFilter && !f.name.toLowerCase().includes(normFilter) && !f.path.toLowerCase().includes(normFilter)) {
        return false;
      }
      return true;
    });

    matched.sort((a, b) => {
      let cmp = 0;
      switch (sortBy) {
        case 'name':
          cmp = (a.name || '').localeCompare(b.name || '');
          break;
        case 'ext':
          cmp = (a.ext || '').localeCompare(b.ext || '');
          break;
        case 'size':
          cmp = a.size - b.size;
          break;
        case 'allocated':
          cmp = (a.allocated ?? a.size) - (b.allocated ?? b.size);
          break;
        case 'mtime':
          cmp = (a.mtime || 0) - (b.mtime || 0);
          break;
      }
      return sortAsc ? cmp : -cmp;
    });

    return {
      visibleFiles: matched.slice(0, limit),
      totalMatches: matched.length,
    };
  }, [allFiles, filterText, extFilter, minSizeMB, limit, sortBy, sortAsc]);

  const handleSort = (col: SortKey) => {
    if (sortBy === col) {
      setSortAsc(!sortAsc);
    } else {
      setSortBy(col);
      setSortAsc(col === 'name' || col === 'ext');
    }
  };

  const SortIcon = ({ col }: { col: SortKey }) => {
    if (sortBy !== col) return null;
    return sortAsc ? <ArrowUp size={12} strokeWidth={1.75} /> : <ArrowDown size={12} strokeWidth={1.75} />;
  };

  if (!rootNode) {
    return (
      <div className="empty-state">
        <FileText size={28} strokeWidth={1.5} />
        <div className="empty-state-title">No scan loaded</div>
        <div className="empty-state-desc">
          Run a scan to inspect and filter the largest individual files on your storage pool.
        </div>
      </div>
    );
  }

  return (
    <div className="table-view-container">
      <div className="table-filter-bar">
        <input
          type="search"
          className="dsm-input"
          placeholder="Search files"
          value={filterText}
          onChange={(e) => {
            setFilterText(e.target.value);
            setLimit(200);
          }}
        />
        <input
          type="text"
          className="dsm-input"
          style={{ width: '136px' }}
          placeholder="Ext (.mkv)"
          value={extFilter}
          onChange={(e) => {
            setExtFilter(e.target.value);
            setLimit(200);
          }}
        />
        <select
          className="dsm-select"
          value={minSizeMB}
          onChange={(e) => {
            setMinSizeMB(Number(e.target.value));
            setLimit(200);
          }}
          aria-label="Minimum file size"
        >
          <option value={0}>Any size</option>
          <option value={10}>Over 10 MB</option>
          <option value={100}>Over 100 MB</option>
          <option value={1024}>Over 1 GB</option>
          <option value={10240}>Over 10 GB</option>
        </select>
        <span className="text-muted tabular" style={{ fontSize: '12px' }}>
          Showing {visibleFiles.length.toLocaleString()} of {totalMatches.toLocaleString()} files
        </span>
      </div>

      <div tabIndex={0} role="region" aria-label="Files list" className="table-scroll-wrapper">
        <table className="dsm-table">
          <thead>
            <tr>
              <th className="sortable" onClick={() => handleSort('name')}>
                <span className="th-inner">File name <SortIcon col="name" /></span>
              </th>
              <th>Path</th>
              <th style={{ width: '120px' }} className="sortable" onClick={() => handleSort('ext')}>
                <span className="th-inner">Type <SortIcon col="ext" /></span>
              </th>
              <th style={{ width: '108px' }} className="sortable num" onClick={() => handleSort('size')}>
                <span className="th-inner">Size <SortIcon col="size" /></span>
              </th>
              <th style={{ width: '108px' }} className="sortable num" onClick={() => handleSort('allocated')}>
                <span className="th-inner">Allocated <SortIcon col="allocated" /></span>
              </th>
              <th style={{ width: '112px' }} className="sortable num" onClick={() => handleSort('mtime')}>
                <span className="th-inner">Modified <SortIcon col="mtime" /></span>
              </th>
            </tr>
          </thead>
          <tbody>
            {visibleFiles.map((file) => (
              <tr key={file.path}>
                <td>{file.name}</td>
                <td className="mono text-muted" title={file.path}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                    <span style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>{file.path}</span>
                    <button
                      type="button"
                      className="row-action-btn"
                      onClick={() => handleCopyPath(file.path)}
                      title="Copy path"
                    >
                      {copiedPath === file.path ? <Check size={12} /> : <Copy size={12} />}
                    </button>
                  </div>
                </td>
                <td>
                  <span className="tag-ext">
                    <span className="color-dot" style={{ backgroundColor: getExtensionColor(file.ext) }} />
                    {file.ext || '—'}
                  </span>
                </td>
                <td className="num tabular">{formatBytes(file.size)}</td>
                <td className="num tabular text-muted">{formatBytes(file.allocated ?? file.size)}</td>
                <td className="num tabular text-muted">
                  {file.mtime ? new Date(file.mtime * 1000).toLocaleDateString() : '—'}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {totalMatches > visibleFiles.length && (
        <div className="table-footer-bar">
          <span className="tabular">
            {(totalMatches - visibleFiles.length).toLocaleString()} additional matching files hidden
          </span>
          <button
            type="button"
            className="dsm-btn dsm-btn-sm"
            onClick={() => setLimit((l) => l + 200)}
          >
            Load 200 more
          </button>
        </div>
      )}
    </div>
  );
};
