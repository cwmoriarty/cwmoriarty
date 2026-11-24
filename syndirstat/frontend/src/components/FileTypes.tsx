import React, { useState, useMemo } from 'react';
import { ArrowDown, ArrowUp, Tag } from 'lucide-react';
import { ExtensionStat } from '../types';
import { formatBytes, getExtensionColor } from '../api/client';

interface FileTypesProps {
  extensions: ExtensionStat[];
  onSelectExtension?: (ext: string) => void;
}

type SortKey = 'ext' | 'size' | 'allocated' | 'count';

export const FileTypes: React.FC<FileTypesProps> = ({ extensions, onSelectExtension }) => {
  const [filterText, setFilterText] = useState('');
  const [sortBy, setSortBy] = useState<SortKey>('size');
  const [sortAsc, setSortAsc] = useState(false);

  const sortedExtensions = useMemo(() => {
    const q = filterText.trim().toLowerCase();
    const list = q ? extensions.filter((e) => e.ext.toLowerCase().includes(q)) : [...extensions];
    list.sort((a, b) => {
      let cmp = 0;
      switch (sortBy) {
        case 'ext':
          cmp = a.ext.localeCompare(b.ext);
          break;
        case 'size':
          cmp = a.size - b.size;
          break;
        case 'allocated':
          cmp = a.allocated - b.allocated;
          break;
        case 'count':
          cmp = a.count - b.count;
          break;
      }
      return sortAsc ? cmp : -cmp;
    });
    return list;
  }, [extensions, filterText, sortBy, sortAsc]);

  const handleSort = (col: SortKey) => {
    if (sortBy === col) {
      setSortAsc(!sortAsc);
    } else {
      setSortBy(col);
      setSortAsc(col === 'ext');
    }
  };

  const SortIcon = ({ col }: { col: SortKey }) => {
    if (sortBy !== col) return null;
    return sortAsc ? <ArrowUp size={12} strokeWidth={1.75} /> : <ArrowDown size={12} strokeWidth={1.75} />;
  };

  if (extensions.length === 0) {
    return (
      <div className="empty-state">
        <Tag size={28} strokeWidth={1.5} />
        <div className="empty-state-title">No file type data</div>
        <div className="empty-state-desc">
          Run a scan to see storage consumption grouped by file extension.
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
          placeholder="Filter extensions"
          value={filterText}
          onChange={(e) => setFilterText(e.target.value)}
        />
        <span className="text-muted tabular" style={{ fontSize: '12px' }}>
          {sortedExtensions.length.toLocaleString()} extensions
        </span>
      </div>

      <div tabIndex={0} role="region" aria-label="File types breakdown" className="table-scroll-wrapper">
        <table className="dsm-table">
          <thead>
            <tr>
              <th style={{ width: '160px' }} className="sortable" onClick={() => handleSort('ext')}>
                <span className="th-inner">Extension <SortIcon col="ext" /></span>
              </th>
              <th style={{ width: '200px' }} className="sortable" onClick={() => handleSort('size')}>
                <span className="th-inner">Share</span>
              </th>
              <th style={{ width: '120px' }} className="sortable num" onClick={() => handleSort('size')}>
                <span className="th-inner">Logical size <SortIcon col="size" /></span>
              </th>
              <th style={{ width: '120px' }} className="sortable num" onClick={() => handleSort('allocated')}>
                <span className="th-inner">Allocated <SortIcon col="allocated" /></span>
              </th>
              <th style={{ width: '100px' }} className="sortable num" onClick={() => handleSort('count')}>
                <span className="th-inner">Files <SortIcon col="count" /></span>
              </th>
            </tr>
          </thead>
          <tbody>
            {sortedExtensions.map((ext) => (
              <tr
                key={ext.ext}
                className={onSelectExtension ? 'clickable-row' : undefined}
                onClick={() => onSelectExtension?.(ext.ext)}
                title={onSelectExtension ? `View all ${ext.ext} files` : undefined}
              >
                <td>
                  <span className="tag-ext">
                    <span className="color-dot" style={{ backgroundColor: getExtensionColor(ext.ext) }} />
                    {ext.ext}
                  </span>
                </td>
                <td>
                  <div className="pct-bar-wrap">
                    <div className="pct-bar-track">
                      <div
                        className="pct-bar-fill"
                        style={{
                          width: `${Math.min(100, ext.percentage)}%`,
                          backgroundColor: getExtensionColor(ext.ext),
                        }}
                      />
                    </div>
                    <span className="pct-val">{ext.percentage.toFixed(1)}%</span>
                  </div>
                </td>
                <td className="num tabular">{formatBytes(ext.size)}</td>
                <td className="num tabular text-muted">{formatBytes(ext.allocated)}</td>
                <td className="num tabular">{ext.count.toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
};
