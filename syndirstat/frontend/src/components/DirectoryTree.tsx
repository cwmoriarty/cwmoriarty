import React, { useState, useMemo, useEffect } from 'react';
import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  File,
  Folder,
  FolderOpen,
  FolderTree,
  Grid2x2,
  Lock,
  Trash2,
} from 'lucide-react';
import { FileNode } from '../types';
import { formatBytes } from '../api/client';

interface DirectoryTreeProps {
  rootNode: FileNode | null;
  initialFilter?: string;
  onOpenInTreemap?: (path: string) => void;
}

type SortKey = 'name' | 'size' | 'allocated' | 'files' | 'dirs' | 'mtime';

interface FlatRow {
  type: 'node' | 'more';
  key: string;
  node?: FileNode;
  depth: number;
  remaining?: number;
  parentPath?: string;
}

const DEFAULT_CHILD_LIMIT = 200;
const FILTER_ROW_CAP = 500;

export const DirectoryTree: React.FC<DirectoryTreeProps> = ({
  rootNode,
  initialFilter,
  onOpenInTreemap,
}) => {
  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(new Set());
  const [childLimits, setChildLimits] = useState<Record<string, number>>({});
  const [sortBy, setSortBy] = useState<SortKey>('size');
  const [sortAsc, setSortAsc] = useState(false);
  const [filterText, setFilterText] = useState(initialFilter || '');

  useEffect(() => {
    if (initialFilter !== undefined) {
      setFilterText(initialFilter);
    }
  }, [initialFilter]);

  // Auto-expand the root node whenever a new scan finishes or loads
  useEffect(() => {
    if (rootNode) {
      setExpandedPaths(new Set([rootNode.path]));
      setChildLimits({});
    } else {
      setExpandedPaths(new Set());
    }
  }, [rootNode]);

  const toggleExpand = (path: string) => {
    setExpandedPaths((prev) => {
      const next = new Set(prev);
      if (next.has(path)) {
        next.delete(path);
      } else {
        next.add(path);
      }
      return next;
    });
  };

  const handleHeaderClick = (col: SortKey) => {
    if (sortBy === col) {
      setSortAsc(!sortAsc);
    } else {
      setSortBy(col);
      setSortAsc(col === 'name');
    }
  };

  const totalRootSize = rootNode?.size || 1;

  const sortChildren = (children: FileNode[]) =>
    [...children].sort((a, b) => {
      if (sortBy === 'name') {
        const cmp = (a.name || '').localeCompare(b.name || '');
        return sortAsc ? cmp : -cmp;
      }
      const getVal = (n: FileNode): number => {
        switch (sortBy) {
          case 'size':
            return n.size;
          case 'allocated':
            return n.allocated ?? n.size;
          case 'files':
            return n.is_dir ? n.files || 0 : 1;
          case 'dirs':
            return n.is_dir ? n.dirs || 0 : 0;
          case 'mtime':
            return n.mtime || 0;
        }
      };
      const diff = getVal(a) - getVal(b);
      return sortAsc ? diff : -diff;
    });

  // When filtering, recursively discover matching paths across the entire tree
  const normalizedFilter = filterText.trim().toLowerCase();

  const { flattenedRows, filterCapped } = useMemo(() => {
    if (!rootNode) return { flattenedRows: [] as FlatRow[], filterCapped: false };
    const rows: FlatRow[] = [];
    let capped = false;

    if (normalizedFilter) {
      const hasMatchInSubtree = (node: FileNode): boolean => {
        if (node.name.toLowerCase().includes(normalizedFilter)) return true;
        if (node.is_dir && node.children) {
          for (const c of node.children) {
            if (hasMatchInSubtree(c)) return true;
          }
        }
        return false;
      };

      const traverseFiltered = (node: FileNode, depth: number) => {
        if (rows.length >= FILTER_ROW_CAP) {
          capped = true;
          return;
        }
        const selfMatches = node.name.toLowerCase().includes(normalizedFilter);
        const childMatches = !selfMatches && node.is_dir && node.children ? node.children.some(hasMatchInSubtree) : false;
        if (!selfMatches && !childMatches) return;

        rows.push({ type: 'node', key: node.path, node, depth });
        if (node.is_dir && node.children) {
          for (const child of sortChildren(node.children)) {
            if (rows.length >= FILTER_ROW_CAP) {
              capped = true;
              break;
            }
            traverseFiltered(child, depth + 1);
          }
        }
      };

      traverseFiltered(rootNode, 0);
      return { flattenedRows: rows, filterCapped: capped };
    }

    const traverse = (node: FileNode, depth: number) => {
      rows.push({ type: 'node', key: node.path, node, depth });

      if (node.is_dir && expandedPaths.has(node.path) && node.children && node.children.length > 0) {
        const sorted = sortChildren(node.children);
        const cap = childLimits[node.path] || DEFAULT_CHILD_LIMIT;
        const visible = sorted.slice(0, cap);

        for (const child of visible) {
          traverse(child, depth + 1);
        }

        if (sorted.length > visible.length) {
          rows.push({
            type: 'more',
            key: `${node.path}::more`,
            depth: depth + 1,
            remaining: sorted.length - visible.length,
            parentPath: node.path,
          });
        }
      }
    };

    traverse(rootNode, 0);
    return { flattenedRows: rows, filterCapped: false };
  }, [rootNode, expandedPaths, childLimits, sortBy, sortAsc, normalizedFilter]);

  const SortIcon = ({ col }: { col: SortKey }) => {
    if (sortBy !== col) return null;
    return sortAsc ? <ArrowUp size={12} strokeWidth={1.75} /> : <ArrowDown size={12} strokeWidth={1.75} />;
  };

  if (!rootNode) {
    return (
      <div className="empty-state">
        <FolderTree size={28} strokeWidth={1.5} />
        <div className="empty-state-title">No scan loaded</div>
        <div className="empty-state-desc">
          Run a scan or load a saved snapshot from History to inspect the directory hierarchy.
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
          placeholder="Filter folders and files"
          value={filterText}
          onChange={(e) => setFilterText(e.target.value)}
        />
        <span className="text-muted tabular" style={{ fontSize: '12px' }}>
          {flattenedRows.filter((r) => r.type === 'node').length.toLocaleString()} visible
          {filterCapped ? ` (capped at ${FILTER_ROW_CAP})` : ''}
        </span>
      </div>

      <div tabIndex={0} role="region" aria-label="Directory breakdown" className="table-scroll-wrapper">
        <table className="dsm-table">
          <thead>
            <tr>
              <th className="sortable" onClick={() => handleHeaderClick('name')}>
                <span className="th-inner">Name <SortIcon col="name" /></span>
              </th>
              <th style={{ width: '160px' }} className="sortable" onClick={() => handleHeaderClick('size')}>
                <span className="th-inner">Share</span>
              </th>
              <th style={{ width: '104px' }} className="sortable num" onClick={() => handleHeaderClick('size')}>
                <span className="th-inner">Size <SortIcon col="size" /></span>
              </th>
              <th style={{ width: '104px' }} className="sortable num" onClick={() => handleHeaderClick('allocated')}>
                <span className="th-inner">Allocated <SortIcon col="allocated" /></span>
              </th>
              <th style={{ width: '80px' }} className="sortable num" onClick={() => handleHeaderClick('files')}>
                <span className="th-inner">Files <SortIcon col="files" /></span>
              </th>
              <th style={{ width: '80px' }} className="sortable num" onClick={() => handleHeaderClick('dirs')}>
                <span className="th-inner">Dirs <SortIcon col="dirs" /></span>
              </th>
              <th style={{ width: '112px' }} className="sortable num" onClick={() => handleHeaderClick('mtime')}>
                <span className="th-inner">Modified <SortIcon col="mtime" /></span>
              </th>
            </tr>
          </thead>
          <tbody>
            {flattenedRows.map((row) => {
              if (row.type === 'more' && row.parentPath) {
                return (
                  <tr key={row.key}>
                    <td colSpan={7}>
                      <div style={{ paddingLeft: `${row.depth * 20}px` }}>
                        <button
                          type="button"
                          className="dsm-btn dsm-btn-sm"
                          onClick={() =>
                            setChildLimits((prev) => ({
                              ...prev,
                              [row.parentPath!]: (prev[row.parentPath!] || DEFAULT_CHILD_LIMIT) + 200,
                            }))
                          }
                        >
                          Show 200 more ({row.remaining?.toLocaleString()} remaining)
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              }

              const node = row.node!;
              const isExpanded = expandedPaths.has(node.path) || Boolean(normalizedFilter);
              const hasKids = node.is_dir && Boolean(node.children && node.children.length > 0);
              const pct = Math.min(100, (node.size / totalRootSize) * 100);

              return (
                <tr key={row.key} onDoubleClick={() => node.is_dir && toggleExpand(node.path)}>
                  <td>
                    <div className="tree-cell" style={{ paddingLeft: `${row.depth * 20}px` }}>
                      <button
                        type="button"
                        className="expander-btn"
                        disabled={!hasKids || Boolean(normalizedFilter)}
                        onClick={(e) => {
                          e.stopPropagation();
                          if (node.is_dir) toggleExpand(node.path);
                        }}
                        aria-label={isExpanded ? 'Collapse folder' : 'Expand folder'}
                      >
                        {hasKids ? (
                          isExpanded ? (
                            <ChevronDown size={14} strokeWidth={1.5} />
                          ) : (
                            <ChevronRight size={14} strokeWidth={1.5} />
                          )
                        ) : null}
                      </button>
                      <span className="row-icon" aria-hidden="true">
                        {node.is_dir ? (
                          node.error ? (
                            <Lock size={15} strokeWidth={1.5} className="text-warn" />
                          ) : node.is_recycle || node.name === '#recycle' ? (
                            <Trash2 size={16} strokeWidth={1.5} />
                          ) : isExpanded ? (
                            <FolderOpen size={16} strokeWidth={1.5} />
                          ) : (
                            <Folder size={16} strokeWidth={1.5} />
                          )
                        ) : (
                          <File size={16} strokeWidth={1.5} />
                        )}
                      </span>
                      <span title={node.error ? `${node.path} — ${node.error}` : node.path}>
                        {node.name}
                      </span>
                      {node.is_dir && !node.error && onOpenInTreemap && (
                        <button
                          type="button"
                          className="row-action-btn"
                          onClick={(e) => {
                            e.stopPropagation();
                            onOpenInTreemap(node.path);
                          }}
                          title="Zoom to folder in Treemap"
                        >
                          <Grid2x2 size={12} strokeWidth={1.5} />
                          <span>Treemap</span>
                        </button>
                      )}
                    </div>
                  </td>
                  <td>
                    <div className="pct-bar-wrap">
                      <div className="pct-bar-track">
                        <div className="pct-bar-fill" style={{ width: `${pct}%` }} />
                      </div>
                      <span className="pct-val">{pct.toFixed(1)}%</span>
                    </div>
                  </td>
                  <td className="num tabular">{formatBytes(node.size)}</td>
                  <td className="num tabular text-muted">{formatBytes(node.allocated ?? node.size)}</td>
                  <td className="num tabular">{node.is_dir ? (node.files || 0).toLocaleString() : '1'}</td>
                  <td className="num tabular">{node.is_dir ? (node.dirs || 0).toLocaleString() : '0'}</td>
                  <td className="num tabular text-muted">
                    {node.mtime ? new Date(node.mtime * 1000).toLocaleDateString() : '—'}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
};
