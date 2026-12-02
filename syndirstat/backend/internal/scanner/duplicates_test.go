package scanner

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"syndirstat/internal/models"
)

func TestScanExcludesPatternsAndAbsPaths(t *testing.T) {
	root := t.TempDir()

	keepDir := filepath.Join(root, "docs")
	nodeMods := filepath.Join(root, "app", "node_modules")
	cacheDir := filepath.Join(root, "plex_cache")
	sparseDir := filepath.Join(root, "backup.sparsebundle")
	for _, d := range []string{keepDir, nodeMods, cacheDir, sparseDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	_ = os.WriteFile(filepath.Join(keepDir, "keep.txt"), bytes.Repeat([]byte("a"), 1024), 0644)
	_ = os.WriteFile(filepath.Join(nodeMods, "dep.js"), bytes.Repeat([]byte("b"), 4096), 0644)
	_ = os.WriteFile(filepath.Join(cacheDir, "thumb.jpg"), bytes.Repeat([]byte("c"), 2048), 0644)
	_ = os.WriteFile(filepath.Join(sparseDir, "band0"), bytes.Repeat([]byte("d"), 8192), 0644)

	sc := NewScanner()
	snap, err := sc.ScanPathWithOptions(root, models.ScanOptions{
		SkipSnapshots:   true,
		OneFilesystem:   false,
		ExcludePatterns: []string{"node_modules", "*.sparsebundle", cacheDir},
	})
	if err != nil {
		t.Fatalf("ScanPathWithOptions failed: %v", err)
	}
	if snap.TotalFiles != 1 || snap.TotalBytes != 1024 {
		t.Fatalf("expected only keep.txt (1 file, 1024 bytes), got %d files / %d bytes", snap.TotalFiles, snap.TotalBytes)
	}
}

func TestFindDuplicatesAndHardlinkExclusion(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "copies")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}

	// Two true duplicates (12 KB each so both head and tail chunks are exercised)
	payloadA := bytes.Repeat([]byte("duplicate-block-"), 768) // 12288 bytes
	fileA1 := filepath.Join(root, "video_a.bin")
	fileA2 := filepath.Join(sub, "video_a_copy.bin")
	_ = os.WriteFile(fileA1, payloadA, 0644)
	_ = os.WriteFile(fileA2, payloadA, 0644)

	// Hardlink to fileA1: must NOT be counted as an extra reclaimable duplicate
	hardlinkA := filepath.Join(sub, "video_a_hardlink.bin")
	if err := os.Link(fileA1, hardlinkA); err != nil {
		t.Fatalf("os.Link failed: %v", err)
	}

	// Same size & same head/tail as payloadA, different middle byte -> must NOT match
	payloadDiffMid := append([]byte(nil), payloadA...)
	payloadDiffMid[len(payloadDiffMid)/2] ^= 0xff
	_ = os.WriteFile(filepath.Join(root, "video_diff_mid.bin"), payloadDiffMid, 0644)

	// Small duplicate (512 bytes) to verify minSizeBytes filtering
	small := bytes.Repeat([]byte("s"), 512)
	_ = os.WriteFile(filepath.Join(root, "s1.txt"), small, 0644)
	_ = os.WriteFile(filepath.Join(sub, "s2.txt"), small, 0644)

	sc := NewScanner()
	snap, err := sc.ScanPathWithOptions(root, models.ScanOptions{OneFilesystem: false})
	if err != nil {
		t.Fatalf("ScanPathWithOptions failed: %v", err)
	}

	report, err := FindDuplicates(context.Background(), snap, 1024)
	if err != nil {
		t.Fatalf("FindDuplicates failed: %v", err)
	}

	if report.GroupsCount != 1 {
		t.Fatalf("expected 1 duplicate group above 1024B, got %d (%+v)", report.GroupsCount, report.Groups)
	}
	if report.DuplicateFilesCount != 1 {
		t.Fatalf("expected 1 redundant file (hardlink excluded), got %d", report.DuplicateFilesCount)
	}
	if report.ReclaimableBytes != int64(len(payloadA)) {
		t.Fatalf("expected %d reclaimable bytes, got %d", len(payloadA), report.ReclaimableBytes)
	}
	if len(report.Groups[0].Files) != 2 {
		t.Fatalf("expected 2 distinct-inode files in group, got %+v", report.Groups[0].Files)
	}
}
