package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"syndirstat/internal/models"
)

func TestScannerBasicTraversal(t *testing.T) {
	tempDir := t.TempDir()

	subDir1 := filepath.Join(tempDir, "media")
	subDir2 := filepath.Join(tempDir, "docs")
	_ = os.MkdirAll(subDir1, 0755)
	_ = os.MkdirAll(subDir2, 0755)
	_ = os.MkdirAll(filepath.Join(tempDir, "empty"), 0755)

	_ = os.WriteFile(filepath.Join(subDir1, "movie.mkv"), make([]byte, 1024*100), 0644)
	_ = os.WriteFile(filepath.Join(subDir1, "song.mp3"), make([]byte, 1024*50), 0644)
	_ = os.WriteFile(filepath.Join(subDir2, "report.pdf"), make([]byte, 1024*25), 0644)
	_ = os.WriteFile(filepath.Join(tempDir, "root.txt"), make([]byte, 1024*10), 0644)

	s := NewScanner()
	snapshot, err := s.ScanPath(tempDir)
	if err != nil {
		t.Fatalf("ScanPath failed: %v", err)
	}

	if snapshot.TotalFiles != 4 {
		t.Errorf("expected 4 files, got %d", snapshot.TotalFiles)
	}
	if snapshot.TotalDirs != 3 {
		t.Errorf("expected 3 subdirs, got %d", snapshot.TotalDirs)
	}

	expectedBytes := int64(1024 * (100 + 50 + 25 + 10))
	if snapshot.TotalBytes != expectedBytes {
		t.Errorf("expected %d bytes, got %d", expectedBytes, snapshot.TotalBytes)
	}

	if len(snapshot.Extensions) != 4 {
		t.Errorf("expected 4 extensions, got %d", len(snapshot.Extensions))
	}
}

func TestScannerSymlinkAvoidance(t *testing.T) {
	tempDir := t.TempDir()

	realDir := filepath.Join(tempDir, "real")
	_ = os.MkdirAll(realDir, 0755)
	_ = os.WriteFile(filepath.Join(realDir, "file.bin"), make([]byte, 2048), 0644)
	_ = os.Symlink(tempDir, filepath.Join(tempDir, "loop"))

	s := NewScanner()
	snapshot, err := s.ScanPath(tempDir)
	if err != nil {
		t.Fatalf("ScanPath failed with symlink: %v", err)
	}

	if snapshot.TotalFiles != 1 {
		t.Errorf("expected 1 file, got %d", snapshot.TotalFiles)
	}
}

func TestScannerHardlinkDeduplication(t *testing.T) {
	tempDir := t.TempDir()
	orig := filepath.Join(tempDir, "orig.dat")
	link := filepath.Join(tempDir, "hardlink.dat")

	data := make([]byte, 64*1024)
	if err := os.WriteFile(orig, data, 0644); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if err := os.Link(orig, link); err != nil {
		t.Skipf("hardlinks unsupported in temp filesystem: %v", err)
	}

	s := NewScanner()
	snapshot, err := s.ScanPath(tempDir)
	if err != nil {
		t.Fatalf("ScanPath failed: %v", err)
	}

	if snapshot.TotalFiles != 2 {
		t.Fatalf("expected 2 logical file entries, got %d", snapshot.TotalFiles)
	}
	if snapshot.TotalBytes != int64(2*len(data)) {
		t.Errorf("expected logical bytes %d, got %d", 2*len(data), snapshot.TotalBytes)
	}
	// Physical allocated space should count the shared inode only once
	if snapshot.TotalAllocated > int64(len(data)+8192) {
		t.Errorf("expected deduplicated allocated bytes near %d, got %d", len(data), snapshot.TotalAllocated)
	}
	if snapshot.HardlinkSavedBytes != int64(len(data)) {
		t.Errorf("expected HardlinkSavedBytes %d, got %d", len(data), snapshot.HardlinkSavedBytes)
	}
}

func TestScannerRecycleAndSynoMetaAccounting(t *testing.T) {
	tempDir := t.TempDir()
	recycleDir := filepath.Join(tempDir, "#recycle")
	eaDir := filepath.Join(tempDir, "@eaDir")
	_ = os.MkdirAll(recycleDir, 0755)
	_ = os.MkdirAll(eaDir, 0755)

	_ = os.WriteFile(filepath.Join(recycleDir, "deleted.bin"), make([]byte, 8192), 0644)
	_ = os.WriteFile(filepath.Join(eaDir, "thumb.jpg"), make([]byte, 2048), 0644)
	_ = os.WriteFile(filepath.Join(tempDir, "keep.txt"), make([]byte, 1024), 0644)

	s := NewScanner()
	snap, err := s.ScanPath(tempDir)
	if err != nil {
		t.Fatalf("ScanPath failed: %v", err)
	}
	if snap.RecycleBytes != 8192 {
		t.Errorf("expected RecycleBytes 8192, got %d", snap.RecycleBytes)
	}
	if snap.SynoMetaBytes != 2048 {
		t.Errorf("expected SynoMetaBytes 2048, got %d", snap.SynoMetaBytes)
	}
}

func TestScannerSkipsSynologySnapshots(t *testing.T) {
	tempDir := t.TempDir()
	liveDir := filepath.Join(tempDir, "docs")
	snapDir := filepath.Join(tempDir, "#snapshot", "GMT+00-2026.11.01")
	_ = os.MkdirAll(liveDir, 0755)
	_ = os.MkdirAll(snapDir, 0755)

	_ = os.WriteFile(filepath.Join(liveDir, "a.txt"), make([]byte, 1024), 0644)
	_ = os.WriteFile(filepath.Join(snapDir, "a.txt"), make([]byte, 1024), 0644)

	s := NewScanner()
	snapshot, err := s.ScanPathWithOptions(tempDir, models.ScanOptions{SkipSnapshots: true, OneFilesystem: true})
	if err != nil {
		t.Fatalf("ScanPathWithOptions failed: %v", err)
	}
	if snapshot.TotalFiles != 1 || snapshot.TotalBytes != 1024 {
		t.Errorf("expected snapshot files skipped (1 file, 1024B), got %d files, %dB", snapshot.TotalFiles, snapshot.TotalBytes)
	}
}

func TestScannerCancellation(t *testing.T) {
	tempDir := t.TempDir()

	// Create enough directories/files so cancellation interrupts mid-walk
	for i := 0; i < 40; i++ {
		p := filepath.Join(tempDir, fmt.Sprintf("dir_%02d", i))
		_ = os.MkdirAll(p, 0755)
		for j := 0; j < 25; j++ {
			_ = os.WriteFile(filepath.Join(p, fmt.Sprintf("f_%02d.dat", j)), []byte("data"), 0644)
		}
	}

	s := NewScanner()
	ch := s.SubscribeProgress()
	defer s.UnsubscribeProgress(ch)

	errCh := make(chan error, 1)
	go func() {
		_, err := s.ScanPath(tempDir)
		errCh <- err
	}()

	// Wait briefly until scan starts, then cancel
	deadline := time.After(2 * time.Second)
	for !s.IsActive() {
		select {
		case <-deadline:
			// Scan may have completed very quickly on fast NVMe; check errCh
			select {
			case err := <-errCh:
				if err != nil && err != ErrScanCancelled {
					t.Fatalf("unexpected scan error: %v", err)
				}
				return
			default:
			}
		case <-time.After(1 * time.Millisecond):
		}
	}
	s.Cancel()

	err := <-errCh
	if err != nil && err != ErrScanCancelled {
		t.Errorf("expected nil or ErrScanCancelled, got %v", err)
	}
	if s.IsActive() {
		t.Errorf("scanner should be inactive after completion/cancellation")
	}
}

func TestExtractExtension(t *testing.T) {
	cases := map[string]string{
		"video.MKV":                    ".mkv",
		".gitignore":                   "[no extension]",
		"README":                       "[no extension]",
		"archive.tar.gz":               ".gz",
		"file.with a very long ext":    "[no extension]",
		"file.extensiontoolonghere123": "[no extension]",
	}
	for input, want := range cases {
		if got := extractExtension(input); got != want {
			t.Errorf("extractExtension(%q) = %q, want %q", input, got, want)
		}
	}
}
