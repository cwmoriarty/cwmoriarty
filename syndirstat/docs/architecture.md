# SynDirStat Architecture

## 1. Overview

SynDirStat is a standalone storage analyzer for Synology DiskStation Manager (DSM 7). It ships as a statically linked Go HTTP daemon embedding a compiled React, TypeScript, and D3 web interface, backed by an embedded SQLite WAL database.

```
+-------------------------------------------------------------------------------+
|                             Synology DSM 7 Desktop                            |
|       (App Launcher: SYNO.SDS.SynDirStat.Instance -> http://<nas>:8742/)      |
+-------------------------------------------------------------------------------+
                                       |
                                       v
+-------------------------------------------------------------------------------+
|                      SynDirStat Embedded HTTP Daemon (Go)                     |
|                                                                               |
|  [REST API, Auth & SSE]  <-->  [Concurrent Scanner]  -->  [POSIX / Btrfs FS]  |
|            |                            |                  (/volume1, shares) |
|            v                            v                                     |
|  [SQLite WAL Database]        [Recurring Scheduler]                           |
|  (/var/packages/syn-dirstat/var/syndirstat.db)                                |
|                                                                               |
|  [Embedded React + Canvas UI]                                                 |
|  (//go:embed all:dist)                                                        |
+-------------------------------------------------------------------------------+
```

---

## 2. Components

### Backend (`backend/`)
- **Zero External Dependencies**: Compiled with `CGO_ENABLED=0` for `linux/amd64` and `linux/arm64`. Runs directly as DSM's unprivileged `syn-dirstat` package user (`conf/privilege`).
- **Concurrent Scanner (`internal/scanner`, `internal/dsm`)**:
  - Uses bounded worker concurrency over `os.ReadDir` (`getdents64`) with atomic progress counters streamed via Server-Sent Events (`/api/scan/events`).
  - Separates logical size (`Size()`) from physical disk blocks (`Blocks * 512`) and deduplicates hardlinked `(dev, ino)` pairs so shared inodes are counted once in physical allocation.
  - Parses `/proc/mounts` on Linux for `OneFilesystem` boundary checks so Btrfs shared-folder subvolumes under `/volume1` (which carry distinct `st_dev` IDs) are scanned cleanly without crossing into unrelated mounts.
  - Tracks `#recycle` bin totals, `@eaDir` / `@syno_ea` metadata totals, and permission-denied directories without aborting the scan.
- **Compact Tree Model & Persistence (`internal/models`, `internal/db`)**:
  - `FileNode` stores only entry names and reconstructs full paths during traversal, cutting in-memory tree size and gzip-compressed SQLite blobs roughly in half on million-file volumes.
  - Lockstep recursive tree diffing (`DiffSnapshots`) computes exact created, deleted, modified, growing, and shrinking counts while retaining the top 500 largest changes in bounded memory.
- **HTTP Streaming & LAN Security (`internal/api`)**:
  - Buffered streaming JSON encoder (`treejson.go`) folds long tails beyond `2,000` entries per folder into an `[aggregate]` summary node for UI responsiveness while `/api/export` streams every node with full paths as CSV or JSON.
  - Weak `ETag` (`304 Not Modified`) caching and pooled `gzip` compression minimize LAN transfer overhead.
  - Enforces same-origin checks on mutating requests and supports optional PBKDF2-SHA256 (`100,000` iterations) password authentication with signed `HttpOnly` cookies and brute-force rate limiting.

### Frontend (`frontend/`)
- **Visibility-Pruned Cushion Treemap (`TreemapView.tsx`)**:
  - Folds sub-pixel items per directory into proportional aggregate tiles prior to `d3.treemapSquarify` layout so large trees render without main-thread stalls.
  - Separates static 2-axis cushion tile rendering from an overlay `<canvas>` backed by a 32×32 spatial grid for O(1) pointer hit-testing.
- **Deferred Tables & Cleanup Filters (`DirectoryTree.tsx`, `FileList.tsx`, `FileTypes.tsx`)**:
  - Uses `useDeferredValue`, single-pass O(N) subtree match marking, and file size/extension/modification-age filters to surface large stale files quickly.

---

## 3. Logical Size vs. Physical Allocation on Btrfs

SynDirStat reports both logical byte totals and physical block allocation to reflect Synology Btrfs behavior accurately:
1. **Snapshots**: `#snapshot` and `@sharesnap` directories are skipped by default so historical Btrfs blocks are not counted multiple times alongside active files.
2. **Transparent Compression**: Shared folders with `zstd` or `zlib` compression allocate fewer physical 512-byte blocks than their apparent logical size.
3. **Inline Extents & Sparse Files**: Small files packed into Btrfs metadata nodes and sparse VM images report exact allocated blocks separately from logical file length.
4. **Recycle Bins**: SMB/AFP deleted files retained under `#recycle` are tallied explicitly on the Overview tab with one-click inspection.
