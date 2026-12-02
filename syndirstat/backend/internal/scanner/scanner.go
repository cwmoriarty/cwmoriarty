package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"syndirstat/internal/dsm"
	"syndirstat/internal/models"
)

var (
	ErrScanCancelled = errors.New("scan cancelled by user")
	ErrPathNotFound  = errors.New("target path does not exist")
)

type inodeKey struct {
	dev uint64
	ino uint64
}

// Scanner coordinates concurrent filesystem traversal and real-time telemetry.
type Scanner struct {
	mu           sync.RWMutex
	active       bool
	cancelFunc   context.CancelFunc
	currentPath  atomic.Value // stores string
	scannedFiles int64
	scannedDirs  int64
	scannedBytes int64
	startTime    time.Time
	elapsed      float64
	lastError    string
	latestResult *models.ScanSnapshot
	estimated    int64

	listeners   map[chan models.ScanProgress]struct{}
	listenersMu sync.Mutex
}

// NewScanner constructs a thread-safe Scanner instance.
func NewScanner() *Scanner {
	s := &Scanner{
		listeners: make(map[chan models.ScanProgress]struct{}),
	}
	s.currentPath.Store("")
	return s
}

// IsActive returns whether a scan is currently running.
func (s *Scanner) IsActive() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.active
}

// Cancel stops an ongoing scan.
func (s *Scanner) Cancel() {
	s.mu.RLock()
	active := s.active
	cancel := s.cancelFunc
	s.mu.RUnlock()
	if active && cancel != nil {
		cancel()
	}
}

// GetStatus snapshots current scan progress without stalling on traversal.
func (s *Scanner) GetStatus() models.ScanProgress {
	s.mu.RLock()
	active := s.active
	start := s.startTime
	elapsedVal := s.elapsed
	lastErr := s.lastError
	latest := s.latestResult
	estimated := s.estimated
	s.mu.RUnlock()

	var elapsed float64
	if active {
		elapsed = time.Since(start).Seconds()
	} else {
		elapsed = elapsedVal
	}

	files := atomic.LoadInt64(&s.scannedFiles)
	var rate int64
	if elapsed > 0 {
		rate = int64(float64(files) / elapsed)
	}

	curPath, _ := s.currentPath.Load().(string)
	snapID := ""
	if latest != nil {
		snapID = latest.ID
	}

	return models.ScanProgress{
		Active:         active,
		CurrentPath:    curPath,
		ScannedFiles:   files,
		ScannedDirs:    atomic.LoadInt64(&s.scannedDirs),
		ScannedBytes:   atomic.LoadInt64(&s.scannedBytes),
		ElapsedSeconds: elapsed,
		ScanRate:       rate,
		Error:          lastErr,
		HasResult:      latest != nil,
		SnapshotID:     snapID,
		EstimatedBytes: estimated,
	}
}

// SubscribeProgress returns a buffered channel receiving live scan events.
func (s *Scanner) SubscribeProgress() chan models.ScanProgress {
	ch := make(chan models.ScanProgress, 32)
	s.listenersMu.Lock()
	s.listeners[ch] = struct{}{}
	s.listenersMu.Unlock()
	return ch
}

// UnsubscribeProgress removes an SSE client channel.
func (s *Scanner) UnsubscribeProgress(ch chan models.ScanProgress) {
	s.listenersMu.Lock()
	if _, ok := s.listeners[ch]; ok {
		delete(s.listeners, ch)
		close(ch)
	}
	s.listenersMu.Unlock()
}

func (s *Scanner) broadcast(p models.ScanProgress) {
	s.listenersMu.Lock()
	defer s.listenersMu.Unlock()
	for ch := range s.listeners {
		select {
		case ch <- p:
		default:
			// Drop oldest or skip when client buffer is full
		}
	}
}

// GetLatestResult returns the most recent completed scan snapshot in memory.
func (s *Scanner) GetLatestResult() *models.ScanSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.latestResult
}

// SetLatestResult updates the stored snapshot (e.g., after DB ID and VolumeInfo assignment)
// and notifies listeners of the finalized state.
func (s *Scanner) SetLatestResult(snap *models.ScanSnapshot) {
	s.mu.Lock()
	s.latestResult = snap
	s.mu.Unlock()
	s.broadcast(s.GetStatus())
}

// CacheLatestResult stores a snapshot loaded from the database (after a restart) without
// notifying listeners, and only if no newer in-memory result exists.
func (s *Scanner) CacheLatestResult(snap *models.ScanSnapshot) {
	s.mu.Lock()
	if s.latestResult == nil {
		s.latestResult = snap
	}
	s.mu.Unlock()
}

// ForgetLatestIfID drops the in-memory result when its snapshot is deleted from history.
func (s *Scanner) ForgetLatestIfID(id string) {
	s.mu.Lock()
	if s.latestResult != nil && s.latestResult.ID == id {
		s.latestResult = nil
	}
	s.mu.Unlock()
}

// ScanPath executes a scan with default options (skip snapshots, stay on same filesystem).
func (s *Scanner) ScanPath(rootPath string) (*models.ScanSnapshot, error) {
	return s.ScanPathWithOptions(rootPath, models.ScanOptions{
		SkipSnapshots: true,
		OneFilesystem: true,
	})
}

// ScanPathWithOptions executes concurrent recursive scanning of a directory.
func (s *Scanner) ScanPathWithOptions(rootPath string, opts models.ScanOptions) (*models.ScanSnapshot, error) {
	return s.ScanPathWithHook(rootPath, opts, nil)
}

// ScanPathWithHook executes concurrent recursive scanning and invokes onComplete before
// marking the scan inactive and emitting the final completion event.
func (s *Scanner) ScanPathWithHook(rootPath string, opts models.ScanOptions, onComplete func(*models.ScanSnapshot)) (*models.ScanSnapshot, error) {
	absPath, err := filepath.Abs(rootPath)
	if err != nil {
		return nil, err
	}

	fi, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrPathNotFound, absPath)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("target path is not a directory: %s", absPath)
	}

	s.mu.Lock()
	if s.active {
		s.mu.Unlock()
		return nil, errors.New("a scan is already in progress")
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.cancelFunc = cancel
	s.active = true
	s.currentPath.Store(absPath)
	atomic.StoreInt64(&s.scannedFiles, 0)
	atomic.StoreInt64(&s.scannedDirs, 0)
	atomic.StoreInt64(&s.scannedBytes, 0)
	s.startTime = time.Now()
	s.elapsed = 0
	s.lastError = ""
	s.estimated = opts.EstimatedBytes
	s.mu.Unlock()

	// Broadcast progress at 10Hz during scan without blocking directory traversal
	tickerStop := make(chan struct{})
	var tickerWG sync.WaitGroup
	tickerWG.Add(1)
	go func() {
		defer tickerWG.Done()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-tickerStop:
				return
			case <-ticker.C:
				s.broadcast(s.GetStatus())
			}
		}
	}()

	finishScan := func(errMsg string) {
		close(tickerStop)
		tickerWG.Wait()
		s.mu.Lock()
		s.active = false
		s.elapsed = time.Since(s.startTime).Seconds()
		s.cancelFunc = nil
		if errMsg != "" {
			s.lastError = errMsg
		}
		s.mu.Unlock()
		s.broadcast(s.GetStatus())
	}

	rootDev, hasRootDev := getDeviceID(fi)
	mountPoints, haveMounts := dsm.MountPoints()
	excluder := compileExcludes(opts.ExcludePatterns)
	rootNode := &models.FileNode{
		Name:  fi.Name(),
		IsDir: true,
		Mtime: fi.ModTime().Unix(),
	}

	workers := runtime.NumCPU()
	if workers < 4 {
		workers = 4
	} else if workers > 8 {
		workers = 8
	}
	sem := make(chan struct{}, workers)

	var seenMu sync.Mutex
	seenInodes := make(map[inodeKey]struct{})
	var hardlinkSavedBytes int64

	var wg sync.WaitGroup
	var cancelled atomic.Bool

	type pendingDir struct {
		node *models.FileNode
		path string
	}

	var processDir func(node *models.FileNode, dirPath string)
	processDir = func(node *models.FileNode, dirPath string) {
		if ctx.Err() != nil {
			cancelled.Store(true)
			return
		}

		s.currentPath.Store(dirPath)
		atomic.AddInt64(&s.scannedDirs, 1)

		entries, err := os.ReadDir(dirPath)
		if err != nil {
			node.Error = err.Error()
			return
		}

		children := make([]*models.FileNode, 0, len(entries))
		var pendingDirs []pendingDir

		for _, entry := range entries {
			if ctx.Err() != nil {
				cancelled.Store(true)
				return
			}

			name := entry.Name()
			entryType := entry.Type()

			// Skip symlinks and special non-regular non-dir entries without extra lstat
			if entryType&os.ModeSymlink != 0 {
				continue
			}
			if entryType&(os.ModeNamedPipe|os.ModeSocket|os.ModeDevice|os.ModeCharDevice|os.ModeIrregular) != 0 {
				continue
			}

			if entry.IsDir() {
				entryPath := models.JoinPath(dirPath, name)
				if isVirtualSystemDir(entryPath) {
					continue
				}
				if opts.SkipSnapshots && (name == "#snapshot" || name == "@sharesnap") {
					continue
				}
				if excluder.matches(entryPath, name) {
					continue
				}

				info, err := entry.Info()
				if err != nil {
					continue
				}
				if info.Mode()&os.ModeSymlink != 0 {
					continue
				}
				if opts.OneFilesystem {
					if haveMounts {
						// Skip only real mount points; Btrfs subvolumes (Synology shared
						// folders) have distinct st_dev values but are the same filesystem.
						if _, isMount := mountPoints[entryPath]; isMount {
							continue
						}
					} else if hasRootDev {
						if dev, ok := getDeviceID(info); ok && dev != rootDev {
							continue
						}
					}
				}

				childDir := &models.FileNode{
					Name:       name,
					IsDir:      true,
					Mtime:      info.ModTime().Unix(),
					IsRecycle:  name == "#recycle",
					IsSynoMeta: name == "@eaDir" || name == "@syno_ea",
				}
				children = append(children, childDir)
				pendingDirs = append(pendingDirs, pendingDir{node: childDir, path: entryPath})
				continue
			}

			if !excluder.empty() {
				entryPath := models.JoinPath(dirPath, name)
				if excluder.matches(entryPath, name) {
					continue
				}
			}

			info, err := entry.Info()
			if err != nil {
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}

			logicalSize := info.Size()
			allocatedSize, isDuplicateHardlink := getPhysicalAllocation(info, &seenMu, seenInodes)
			if isDuplicateHardlink {
				atomic.AddInt64(&hardlinkSavedBytes, logicalSize)
			} else if allocatedSize == 0 && logicalSize > 0 {
				allocatedSize = logicalSize
			}

			atomic.AddInt64(&s.scannedFiles, 1)
			atomic.AddInt64(&s.scannedBytes, logicalSize)

			children = append(children, &models.FileNode{
				Name:      name,
				IsDir:     false,
				Size:      logicalSize,
				Allocated: allocatedSize,
				Mtime:     info.ModTime().Unix(),
				Ext:       extractExtension(name),
			})
		}

		node.Children = children

		// Fan out child directories using the deadlock-free semaphore pattern:
		// dispatch into worker pool if a slot is available, otherwise recurse inline.
		for _, sub := range pendingDirs {
			if ctx.Err() != nil {
				cancelled.Store(true)
				return
			}
			select {
			case sem <- struct{}{}:
				wg.Add(1)
				go func(d pendingDir) {
					defer func() {
						<-sem
						wg.Done()
					}()
					processDir(d.node, d.path)
				}(sub)
			default:
				processDir(sub.node, sub.path)
			}
		}
	}

	processDir(rootNode, absPath)
	wg.Wait()

	if cancelled.Load() || ctx.Err() != nil {
		finishScan(ErrScanCancelled.Error())
		return nil, ErrScanCancelled
	}

	s.currentPath.Store("Saving snapshot")

	// Single sequential bottom-up aggregation & sorting pass (zero lock contention)
	extStats := make(map[string]*models.ExtensionStat)
	agg := &aggSummary{accessErrors: []models.AccessError{}}
	aggregateAndSort(rootNode, absPath, extStats, agg, false, false)

	sortedExts := make([]models.ExtensionStat, 0, len(extStats))
	for _, st := range extStats {
		if rootNode.Size > 0 {
			st.Percentage = float64(st.Size) / float64(rootNode.Size) * 100.0
		}
		sortedExts = append(sortedExts, *st)
	}
	sort.Slice(sortedExts, func(i, j int) bool {
		return sortedExts[i].Size > sortedExts[j].Size
	})

	duration := time.Since(s.startTime).Seconds()

	snapshot := &models.ScanSnapshot{
		CreatedAt:          time.Now(),
		VolumePath:         extractVolumeRoot(absPath),
		RootPath:           absPath,
		TotalBytes:         rootNode.Size,
		TotalAllocated:     rootNode.Allocated,
		TotalFiles:         rootNode.Files,
		TotalDirs:          rootNode.Dirs,
		DurationSecs:       duration,
		RecycleBytes:       agg.recycleBytes,
		SynoMetaBytes:      agg.synoMetaBytes,
		HardlinkSavedBytes: atomic.LoadInt64(&hardlinkSavedBytes),
		InaccessibleDirs:   agg.inaccessibleDirs,
		AccessErrors:       agg.accessErrors,
		Root:               rootNode,
		Extensions:         sortedExts,
	}

	if onComplete != nil {
		onComplete(snapshot)
	}

	s.mu.Lock()
	s.latestResult = snapshot
	s.mu.Unlock()

	finishScan("")
	return snapshot, nil
}

type aggSummary struct {
	recycleBytes     int64
	synoMetaBytes    int64
	inaccessibleDirs int64
	accessErrors     []models.AccessError
}

const maxAccessErrors = 100

// aggregateAndSort computes bottom-up directory totals, sorts children descending by size,
// tracks Synology #recycle/@eaDir/access errors, and populates extStats without locks.
func aggregateAndSort(
	node *models.FileNode,
	nodePath string,
	extStats map[string]*models.ExtensionStat,
	agg *aggSummary,
	inRecycle bool,
	inSynoMeta bool,
) {
	if !node.IsDir {
		return
	}

	if node.Error != "" {
		agg.inaccessibleDirs++
		if len(agg.accessErrors) < maxAccessErrors {
			agg.accessErrors = append(agg.accessErrors, models.AccessError{
				Path:  nodePath,
				Error: node.Error,
			})
		}
	}

	thisRecycle := inRecycle || node.IsRecycle || node.Name == "#recycle"
	thisSynoMeta := inSynoMeta || node.IsSynoMeta || node.Name == "@eaDir" || node.Name == "@syno_ea"

	var dirLogical int64
	var dirAllocated int64
	var dirFiles int64
	var dirDirs int64

	for _, child := range node.Children {
		if child.IsDir {
			aggregateAndSort(child, models.JoinPath(nodePath, child.Name), extStats, agg, thisRecycle, thisSynoMeta)
			dirLogical += child.Size
			dirAllocated += child.Allocated
			dirFiles += child.Files
			dirDirs += 1 + child.Dirs
		} else {
			dirLogical += child.Size
			dirAllocated += child.Allocated
			dirFiles++

			if thisRecycle {
				agg.recycleBytes += child.Size
			}
			if thisSynoMeta {
				agg.synoMetaBytes += child.Size
			}

			stat, exists := extStats[child.Ext]
			if !exists {
				stat = &models.ExtensionStat{Ext: child.Ext}
				extStats[child.Ext] = stat
			}
			stat.Size += child.Size
			stat.Allocated += child.Allocated
			stat.Count++
		}
	}

	sort.Slice(node.Children, func(i, j int) bool {
		if node.Children[i].Size == node.Children[j].Size {
			return node.Children[i].Name < node.Children[j].Name
		}
		return node.Children[i].Size > node.Children[j].Size
	})

	node.Size = dirLogical
	node.Allocated = dirAllocated
	node.Files = dirFiles
	node.Dirs = dirDirs
}

func isVirtualSystemDir(path string) bool {
	switch path {
	case "/proc", "/sys", "/dev", "/run":
		return true
	}
	return false
}

type excludeMatcher struct {
	absPrefixes []string
	nameGlobs   []string
}

func compileExcludes(patterns []string) excludeMatcher {
	var m excludeMatcher
	for _, raw := range patterns {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "/") {
			clean := filepath.Clean(p)
			if clean != "/" {
				m.absPrefixes = append(m.absPrefixes, clean)
			}
		} else {
			m.nameGlobs = append(m.nameGlobs, p)
		}
	}
	return m
}

func (m excludeMatcher) empty() bool {
	return len(m.absPrefixes) == 0 && len(m.nameGlobs) == 0
}

func (m excludeMatcher) matches(fullPath, baseName string) bool {
	if m.empty() {
		return false
	}
	for _, prefix := range m.absPrefixes {
		if fullPath == prefix || strings.HasPrefix(fullPath, prefix+"/") {
			return true
		}
	}
	for _, glob := range m.nameGlobs {
		if glob == baseName {
			return true
		}
		if matched, err := filepath.Match(glob, baseName); err == nil && matched {
			return true
		}
	}
	return false
}

func extractExtension(name string) string {
	idx := strings.LastIndex(name, ".")
	if idx > 0 && idx < len(name)-1 {
		ext := strings.ToLower(name[idx:])
		if len(ext) <= 16 && !strings.ContainsAny(ext, " \t") {
			return ext
		}
	}
	return "[no extension]"
}

func extractVolumeRoot(path string) string {
	parts := strings.Split(filepath.Clean(path), string(filepath.Separator))
	if len(parts) >= 2 && strings.HasPrefix(parts[1], "volume") {
		return "/" + parts[1]
	}
	return "/"
}

func getDeviceID(fi os.FileInfo) (uint64, bool) {
	if sys := fi.Sys(); sys != nil {
		if stat, ok := sys.(*syscall.Stat_t); ok {
			return uint64(stat.Dev), true
		}
	}
	return 0, false
}

// getPhysicalAllocation returns physical disk bytes allocated by a file and whether it
// is a duplicate hardlink whose blocks were already counted.
func getPhysicalAllocation(fi os.FileInfo, seenMu *sync.Mutex, seenInodes map[inodeKey]struct{}) (int64, bool) {
	if sys := fi.Sys(); sys != nil {
		if stat, ok := sys.(*syscall.Stat_t); ok {
			if stat.Nlink > 1 {
				key := inodeKey{dev: uint64(stat.Dev), ino: uint64(stat.Ino)}
				seenMu.Lock()
				_, seen := seenInodes[key]
				if !seen {
					seenInodes[key] = struct{}{}
				}
				seenMu.Unlock()
				if seen {
					return 0, true
				}
			}
			return int64(stat.Blocks) * 512, false
		}
	}
	return fi.Size(), false
}
