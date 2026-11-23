import React, { useRef, useEffect, useState, useMemo, useCallback } from 'react';
import * as d3 from 'd3';
import { ArrowUp, ChevronRight, Folder, Grid2x2 } from 'lucide-react';
import { FileNode } from '../types';
import { formatBytes, getExtensionColor } from '../api/client';

interface TreemapViewProps {
  rootNode: FileNode | null;
  shadingMode: 'cushion' | 'flat';
  colorBy: 'extension' | 'folder' | 'depth';
  minRectSize: number;
}

interface RenderRect {
  node: FileNode;
  drillTarget: FileNode | null;
  parentDir: FileNode | null;
  x0: number;
  y0: number;
  x1: number;
  y1: number;
  w: number;
  h: number;
  depth: number;
  color: string;
}

interface BranchBox {
  node: FileNode;
  x0: number;
  y0: number;
  w: number;
  h: number;
}

export const TreemapView: React.FC<TreemapViewProps> = ({
  rootNode,
  shadingMode,
  colorBy,
  minRectSize,
}) => {
  const baseCanvasRef = useRef<HTMLCanvasElement | null>(null);
  const overlayCanvasRef = useRef<HTMLCanvasElement | null>(null);
  const containerRef = useRef<HTMLDivElement | null>(null);

  const [canvasSize, setCanvasSize] = useState<{ width: number; height: number }>({ width: 0, height: 0 });
  const [currentZoomNode, setCurrentZoomNode] = useState<FileNode | null>(rootNode);
  const [hoveredRect, setHoveredRect] = useState<RenderRect | null>(null);
  const [selectedRect, setSelectedRect] = useState<RenderRect | null>(null);
  const [searchQuery, setSearchQuery] = useState('');
  const [tooltipPos, setTooltipPos] = useState<{ x: number; y: number } | null>(null);

  useEffect(() => {
    setCurrentZoomNode(rootNode);
    setHoveredRect(null);
    setSelectedRect(null);
  }, [rootNode]);

  // Track container dimensions accurately on mount and resize
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const updateSize = () => {
      const w = Math.floor(el.clientWidth);
      const h = Math.floor(el.clientHeight);
      setCanvasSize((prev) => (prev.width === w && prev.height === h ? prev : { width: w, height: h }));
    };

    updateSize();
    const ro = new ResizeObserver(updateSize);
    ro.observe(el);
    return () => ro.disconnect();
  }, [rootNode]);

  const branchHue = useCallback((name: string): number => {
    let h = 0;
    for (let i = 0; i < name.length; i++) {
      h = (h << 5) - h + name.charCodeAt(i);
      h |= 0;
    }
    return Math.abs(h) % 360;
  }, []);

  // Compute D3 Squarified Treemap layout
  const { rects, branchBoxes } = useMemo<{ rects: RenderRect[]; branchBoxes: BranchBox[] }>(() => {
    if (!currentZoomNode || canvasSize.width <= 0 || canvasSize.height <= 0) {
      return { rects: [], branchBoxes: [] };
    }

    const hierarchy = d3
      .hierarchy<FileNode>(currentZoomNode)
      .sum((d) => (d.is_dir ? 0 : d.size))
      .sort((a, b) => (b.value || 0) - (a.value || 0));

    const treemapLayout = d3
      .treemap<FileNode>()
      .size([canvasSize.width, canvasSize.height])
      .tile(d3.treemapSquarify.ratio(1.2))
      .paddingInner(1)
      .paddingOuter(1)
      .round(true);

    treemapLayout(hierarchy);

    const leaves: RenderRect[] = [];
    const branches: BranchBox[] = [];
    const minArea = Math.max(1, minRectSize);

    // Collect top-level subdirectory bounds inside current zoom view for clear framing
    for (const child of hierarchy.children || []) {
      const box = child as d3.HierarchyRectangularNode<FileNode>;
      const w = box.x1 - box.x0;
      const h = box.y1 - box.y0;
      if (box.data.is_dir && w > 6 && h > 6) {
        branches.push({ node: box.data, x0: box.x0, y0: box.y0, w, h });
      }
    }

    for (const rawLeaf of hierarchy.leaves()) {
      const leaf = rawLeaf as d3.HierarchyRectangularNode<FileNode>;
      const w = leaf.x1 - leaf.x0;
      const h = leaf.y1 - leaf.y0;
      if (w <= 0 || h <= 0 || w * h < minArea) continue;

      // Determine the immediate child folder (depth === 1) for step-down drill-in
      const ancestors = leaf.ancestors();
      const topBranch = ancestors.find((a) => a.depth === 1 && a.data.is_dir)?.data || null;
      const parentDir = leaf.parent && leaf.parent.data !== currentZoomNode ? leaf.parent.data : null;

      let color = '#6b7280';
      if (colorBy === 'extension') {
        color = getExtensionColor(leaf.data.ext || '[no extension]');
      } else if (colorBy === 'folder') {
        const key = topBranch?.name || leaf.parent?.data.name || leaf.data.name;
        color = `hsl(${branchHue(key)}, 54%, 44%)`;
      } else if (colorBy === 'depth') {
        const lightness = Math.max(26, 62 - leaf.depth * 6);
        color = `hsl(214, 65%, ${lightness}%)`;
      }

      leaves.push({
        node: leaf.data,
        drillTarget: topBranch || (leaf.data.is_dir ? leaf.data : null),
        parentDir,
        x0: leaf.x0,
        y0: leaf.y0,
        x1: leaf.x1,
        y1: leaf.y1,
        w,
        h,
        depth: leaf.depth,
        color,
      });
    }

    return { rects: leaves, branchBoxes: branches };
  }, [currentZoomNode, canvasSize, colorBy, minRectSize, branchHue]);

  const normalizedQuery = searchQuery.trim().toLowerCase();

  const matchCount = useMemo(() => {
    if (!normalizedQuery) return 0;
    let count = 0;
    for (const r of rects) {
      if (
        r.node.name.toLowerCase().includes(normalizedQuery) ||
        r.node.path.toLowerCase().includes(normalizedQuery)
      ) {
        count++;
      }
    }
    return count;
  }, [rects, normalizedQuery]);

  // Base Canvas Layer: redraws only when geometry, shading, or search changes
  useEffect(() => {
    const canvas = baseCanvasRef.current;
    if (!canvas || canvasSize.width <= 0 || canvasSize.height <= 0) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const { width, height } = canvasSize;
    const dpr = window.devicePixelRatio || 1;

    canvas.width = width * dpr;
    canvas.height = height * dpr;
    canvas.style.width = `${width}px`;
    canvas.style.height = `${height}px`;

    ctx.resetTransform();
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, width, height);

    const isCushion = shadingMode === 'cushion';
    const hasSearch = normalizedQuery.length > 0;

    for (const r of rects) {
      const isMatch =
        hasSearch &&
        (r.node.name.toLowerCase().includes(normalizedQuery) ||
          r.node.path.toLowerCase().includes(normalizedQuery));

      ctx.globalAlpha = hasSearch && !isMatch ? 0.18 : 1;
      ctx.fillStyle = r.color;
      ctx.fillRect(r.x0, r.y0, r.w, r.h);

      if (isCushion && r.w > 3 && r.h > 3) {
        const grad = ctx.createLinearGradient(r.x0, r.y0, r.x1, r.y1);
        grad.addColorStop(0, 'rgba(255, 255, 255, 0.34)');
        grad.addColorStop(0.28, 'rgba(255, 255, 255, 0.06)');
        grad.addColorStop(0.55, 'rgba(0, 0, 0, 0)');
        grad.addColorStop(1, 'rgba(0, 0, 0, 0.44)');
        ctx.fillStyle = grad;
        ctx.fillRect(r.x0, r.y0, r.w, r.h);
      }

      if (r.w > 2 && r.h > 2) {
        ctx.strokeStyle = isMatch ? '#fbbf24' : 'rgba(0, 0, 0, 0.38)';
        ctx.lineWidth = isMatch ? 1.5 : 0.5;
        ctx.strokeRect(r.x0, r.y0, r.w, r.h);
      }

      // Render crisp filename & size labels inside sufficiently large tiles
      if (r.w >= 68 && r.h >= 22) {
        ctx.save();
        ctx.beginPath();
        ctx.rect(r.x0 + 4, r.y0 + 3, r.w - 8, r.h - 6);
        ctx.clip();
        ctx.font = '500 11px -apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", sans-serif';
        ctx.textBaseline = 'top';
        ctx.fillStyle = 'rgba(0, 0, 0, 0.55)';
        ctx.fillText(r.node.name, r.x0 + 6, r.y0 + 6);
        ctx.fillStyle = 'rgba(255, 255, 255, 0.94)';
        ctx.fillText(r.node.name, r.x0 + 5, r.y0 + 5);
        if (r.h >= 38 && r.w >= 88) {
          ctx.font = '400 10px ui-monospace, SFMono-Regular, Menlo, monospace';
          ctx.fillStyle = 'rgba(255, 255, 255, 0.78)';
          ctx.fillText(formatBytes(r.node.size), r.x0 + 5, r.y0 + 20);
        }
        ctx.restore();
      }
    }

    ctx.globalAlpha = 1;

    // Subtle branch boundaries so folder hierarchy reads clearly
    if (!hasSearch) {
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.14)';
      ctx.lineWidth = 1;
      for (const b of branchBoxes) {
        ctx.strokeRect(b.x0 + 0.5, b.y0 + 0.5, b.w - 1, b.h - 1);
      }
    }
  }, [rects, branchBoxes, canvasSize, shadingMode, normalizedQuery]);

  // Overlay Canvas Layer: draws ONLY hover & selection outlines at full 60-120 FPS
  useEffect(() => {
    const canvas = overlayCanvasRef.current;
    if (!canvas || canvasSize.width <= 0 || canvasSize.height <= 0) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const { width, height } = canvasSize;
    const dpr = window.devicePixelRatio || 1;

    if (canvas.width !== width * dpr || canvas.height !== height * dpr) {
      canvas.width = width * dpr;
      canvas.height = height * dpr;
      canvas.style.width = `${width}px`;
      canvas.style.height = `${height}px`;
    }

    ctx.resetTransform();
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, width, height);

    if (hoveredRect) {
      if (hoveredRect.drillTarget) {
        const branch = branchBoxes.find((b) => b.node === hoveredRect.drillTarget);
        if (branch) {
          ctx.strokeStyle = 'rgba(255, 255, 255, 0.4)';
          ctx.lineWidth = 1.5;
          ctx.strokeRect(branch.x0 + 0.5, branch.y0 + 0.5, branch.w - 1, branch.h - 1);
        }
      }
      ctx.strokeStyle = '#ffffff';
      ctx.lineWidth = 2;
      ctx.strokeRect(hoveredRect.x0 + 0.5, hoveredRect.y0 + 0.5, Math.max(1, hoveredRect.w - 1), Math.max(1, hoveredRect.h - 1));
    }

    if (selectedRect) {
      ctx.strokeStyle = '#2589ff';
      ctx.lineWidth = 2.5;
      ctx.strokeRect(selectedRect.x0 + 0.5, selectedRect.y0 + 0.5, Math.max(1, selectedRect.w - 1), Math.max(1, selectedRect.h - 1));
    }
  }, [hoveredRect, selectedRect, branchBoxes, canvasSize]);

  const handleMouseMove = (e: React.MouseEvent<HTMLCanvasElement>) => {
    const canvas = overlayCanvasRef.current;
    if (!canvas) return;
    const rect = canvas.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;

    const hit = rects.find((r) => x >= r.x0 && x <= r.x1 && y >= r.y0 && y <= r.y1) || null;
    setHoveredRect(hit);
    setTooltipPos(hit ? { x: e.clientX, y: e.clientY } : null);
  };

  const handleMouseLeave = () => {
    setHoveredRect(null);
    setTooltipPos(null);
  };

  const handleClick = () => {
    if (hoveredRect) {
      setSelectedRect(hoveredRect);
    }
  };

  const zoomToNode = useCallback((target: FileNode | null) => {
    if (!target) return;
    setCurrentZoomNode(target);
    setHoveredRect(null);
    setSelectedRect(null);
  }, []);

  const handleDoubleClick = (e: React.MouseEvent<HTMLCanvasElement>) => {
    if (!hoveredRect) return;
    // Shift + Double-click jumps directly to the immediate containing folder;
    // plain double-click drills one folder level down.
    const nextTarget = e.shiftKey ? hoveredRect.parentDir : hoveredRect.drillTarget;
    if (nextTarget && nextTarget !== currentZoomNode) {
      zoomToNode(nextTarget);
    }
  };

  const breadcrumbs = useMemo(() => {
    if (!rootNode || !currentZoomNode) return [];
    const chain: FileNode[] = [];
    const findChain = (curr: FileNode, target: FileNode): boolean => {
      chain.push(curr);
      if (curr === target) return true;
      if (curr.children) {
        for (const child of curr.children) {
          if (child.is_dir && findChain(child, target)) return true;
        }
      }
      chain.pop();
      return false;
    };
    findChain(rootNode, currentZoomNode);
    return chain;
  }, [rootNode, currentZoomNode]);

  const navigateParent = useCallback(() => {
    if (breadcrumbs.length >= 2) {
      zoomToNode(breadcrumbs[breadcrumbs.length - 2]);
    }
  }, [breadcrumbs, zoomToNode]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (document.activeElement?.tagName === 'INPUT') {
        if (e.key === 'Escape') {
          setSearchQuery('');
          (document.activeElement as HTMLElement).blur();
        }
        return;
      }
      if (e.key === 'Backspace' || (e.altKey && e.key === 'ArrowUp')) {
        e.preventDefault();
        navigateParent();
      } else if (e.key === 'Escape') {
        setSelectedRect(null);
        setSearchQuery('');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [navigateParent]);

  if (!rootNode) {
    return (
      <div className="empty-state">
        <Grid2x2 size={28} strokeWidth={1.5} />
        <div className="empty-state-title">No scan loaded</div>
        <div className="empty-state-desc">
          Select a volume or folder path in the toolbar and click Scan to generate a treemap.
        </div>
      </div>
    );
  }

  return (
    <div className="treemap-view-wrapper">
      <div className="treemap-bar">
        <div className="breadcrumbs" aria-label="Folder breadcrumbs">
          {breadcrumbs.map((crumb, idx) => (
            <React.Fragment key={crumb.path}>
              {idx > 0 && (
                <span className="crumb-sep" aria-hidden="true">
                  <ChevronRight size={14} strokeWidth={1.5} />
                </span>
              )}
              <button
                type="button"
                className={`crumb-btn ${idx === breadcrumbs.length - 1 ? 'active' : ''}`}
                onClick={() => idx < breadcrumbs.length - 1 && zoomToNode(crumb)}
                title={crumb.path}
              >
                {crumb.name || crumb.path}
              </button>
            </React.Fragment>
          ))}
        </div>

        <div className="treemap-bar-actions">
          {normalizedQuery && (
            <span className="match-count tabular">
              {matchCount.toLocaleString()} {matchCount === 1 ? 'match' : 'matches'}
            </span>
          )}
          <input
            type="search"
            className="dsm-input dsm-search-sm"
            placeholder="Filter view"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            aria-label="Highlight matching files in treemap"
          />
          <button
            type="button"
            className="dsm-btn dsm-btn-sm"
            disabled={breadcrumbs.length < 2}
            onClick={navigateParent}
          >
            <ArrowUp size={14} strokeWidth={1.5} />
            <span>Up</span>
          </button>
        </div>
      </div>

      <div className="treemap-canvas-container" ref={containerRef}>
        <canvas ref={baseCanvasRef} className="treemap-canvas-layer" />
        <canvas
          ref={overlayCanvasRef}
          className="treemap-canvas-layer"
          onMouseMove={handleMouseMove}
          onMouseLeave={handleMouseLeave}
          onClick={handleClick}
          onDoubleClick={handleDoubleClick}
        />

        {hoveredRect && tooltipPos && (
          <div
            className="treemap-tooltip"
            style={{
              left: `${Math.min(window.innerWidth - 416, tooltipPos.x + 14)}px`,
              top: `${Math.min(window.innerHeight - 170, tooltipPos.y + 14)}px`,
            }}
          >
            <div className="tt-name">{hoveredRect.node.name}</div>
            <div className="tt-row">
              <span>Path</span>
              <strong className="mono">{hoveredRect.node.path}</strong>
            </div>
            <div className="tt-row">
              <span>Logical size</span>
              <strong className="tabular">{formatBytes(hoveredRect.node.size)}</strong>
            </div>
            <div className="tt-row">
              <span>Allocated</span>
              <strong className="tabular">{formatBytes(hoveredRect.node.allocated ?? hoveredRect.node.size)}</strong>
            </div>
            <div className="tt-row">
              <span>Type</span>
              <strong className="mono">
                {hoveredRect.node.is_dir ? 'Directory' : hoveredRect.node.ext || '[no extension]'}
              </strong>
            </div>
            <div className="tt-row">
              <span>Modified</span>
              <strong className="tabular">{new Date(hoveredRect.node.mtime * 1000).toLocaleString()}</strong>
            </div>
          </div>
        )}
      </div>

      <div className="treemap-footer">
        {selectedRect ? (
          <>
            <span className="treemap-footer-path">
              <strong className="mono">{selectedRect.node.path}</strong>
              {' · '}
              <span className="tabular">{formatBytes(selectedRect.node.size)}</span>
            </span>
            {selectedRect.parentDir && (
              <button
                type="button"
                className="dsm-btn dsm-btn-sm"
                onClick={() => zoomToNode(selectedRect.parentDir)}
              >
                <Folder size={14} strokeWidth={1.5} />
                <span>Zoom to containing folder</span>
              </button>
            )}
          </>
        ) : (
          <span>
            Click block to inspect · Double-click to step into folder · <span className="keycap">Backspace</span> parent
          </span>
        )}
      </div>
    </div>
  );
};
