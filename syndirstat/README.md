# SynDirStat

Native storage visualization and analysis package for Synology DiskStation Manager (DSM 7).

**SynDirStat** inspects Synology volumes using concurrent POSIX traversal, maps directory trees into interactive squarified and cushion treemaps, and stores compressed SQLite scan snapshots for historical change analysis.

---

## Features

- **Squarified and Cushion Treemaps**:
  - D3 squarified layout rendered with two-layer Canvas caching for responsive hover and zoom.
  - Configurable 3D cushion ridge shading or flat tiles, colored by file extension, folder branch, or tree depth.
  - Breadcrumb navigation, step-in folder zoom, and instant view filtering.
- **Historical Snapshots and Comparison**:
  - Stores gzip-compressed directory snapshots in an embedded SQLite WAL database.
  - Compares any two snapshots to list growing directories, shrinking directories, created files, deleted files, and modified files.
  - Configurable snapshot retention limits and manual pruning.
- **Concurrent Filesystem Scanner**:
  - Bounded parallel traversal using `os.ReadDir` with lock-free atomic telemetry over SSE.
  - Tracks both logical file size and physical disk allocation with hardlink inode deduplication.
  - Skips `#snapshot` / `@sharesnap` trees and stays on a single filesystem by default to avoid double-counting.
- **Native DSM 7 Package**:
  - Self-contained Go binary with embedded React frontend (`CGO_ENABLED=0`), zero runtime dependencies.
  - Runs unprivileged under Synology `package` permissions (`conf/privilege`).
  - Export full scan snapshots as CSV or JSON.

---

## Installation on Synology DSM

### Manual Install (Direct SPK)
1. Download `syn-dirstat-all-1.0.0.spk` (universal x86_64 + ARM64) from [https://cpan.zip](https://cpan.zip).
2. Open **Package Center** in DSM and click **Manual Install**.
3. Upload the `.spk` file and complete the wizard.

### Community Package Source
1. Open **Package Center** in DSM.
2. Go to **Settings** -> **Package Sources** -> **Add**.
3. Enter:
   - **Name**: `cpan.zip`
   - **Location**: `https://cpan.zip`
4. Click **OK**, switch to the **Community** tab, and install **SynDirStat**.

---

## Build and Development

### Prerequisites
- Go 1.22+
- Node.js 18+
- Python 3 (for POSIX GNU tar SPK assembly)

### Compile Binaries and SPK Packages
```bash
# Build React frontend, embed assets, and compile Go binaries for amd64, arm64, and local host
./scripts/build.sh

# Assemble Synology SPK packages
./scripts/package.sh

# Update community package repository feed and landing page
./scripts/update-repo.sh
```

### Run Tests
```bash
cd backend
go test -race -v ./...
```

---

## License

MIT License.
