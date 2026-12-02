# SynDirStat

Storage capacity and treemap analyzer for Synology DiskStation Manager (DSM 7).

**SynDirStat** scans Synology volumes using bounded concurrent POSIX traversal, maps directory hierarchies into interactive squarified and cushion treemaps, and stores compressed SQLite snapshots for historical comparison.

---

## Features

- **Squarified and Cushion Treemaps**:
  - Visibility-pruned D3 squarified layout rendered with two-layer Canvas caching and a 32×32 spatial hit-test grid.
  - Configurable 3D cushion ridge shading or flat tiles, colored by file extension, folder branch, or tree depth.
  - Breadcrumb navigation, step-in folder zoom, and keyboard shortcuts (`1`–`8` tabs, `/` filter, `Backspace` parent).
- **Duplicate Finder, Exclusions & Alerts**:
  - On-demand duplicate file finder (exact size -> hardlink filter -> 4 KB head/tail -> full SHA-256) showing reclaimable space and copyable paths.
  - Custom folder/glob/absolute-path exclusions to skip cache and bundle directories during scans.
  - Per-folder growth breakdown in the History trend chart and webhook threshold alerts (Slack, Discord, ntfy, or JSON) on scheduled scans.
- **Historical Snapshots and Scheduled Scans**:
  - Stores gzip-compressed directory snapshots in an embedded SQLite WAL database with ETag HTTP caching.
  - Compares any two snapshots in bounded memory to report exact change counts and the largest growing/shrinking folders and created, deleted, or modified files.
  - Built-in recurring scan scheduler (`hourly`, `daily`, `weekly`) and configurable retention pruning.
- **Accurate NAS & Btrfs Accounting**:
  - Bounded parallel `os.ReadDir` traversal with live SSE progress, byte-rate ETA, and hardlink inode deduplication.
  - Respects Linux `/proc/mounts` boundaries so Btrfs shared-folder subvolumes under `/volume1` are traversed while external mounts and `#snapshot` / `@sharesnap` trees stay isolated.
  - Reports `#recycle` bin usage, `@eaDir` metadata overhead, Btrfs mount compression, and skipped permission-restricted folders.
- **Native DSM 7 Package & LAN Security**:
  - Self-contained static Go binary with embedded React frontend (`CGO_ENABLED=0`), zero runtime dependencies.
  - Runs unprivileged under Synology `package` permissions (`conf/privilege`) with same-origin CSRF enforcement and optional PBKDF2-SHA256 access password protection.
  - Streams full scan exports as CSV or JSON, and filters individual files by size, extension, and modification age.

---

## Installation on Synology DSM 7

### Manual Install (Direct SPK)
1. Download `syn-dirstat-all-1.2.0.spk` (universal x86_64 + ARM64) from [https://cpan.zip](https://cpan.zip).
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
go test -race -count=1 ./...
```

---

## License

MIT License.
