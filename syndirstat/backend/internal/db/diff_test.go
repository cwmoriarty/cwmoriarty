package db

import (
	"fmt"
	"testing"

	"syndirstat/internal/models"
)

func TestDiffSnapshotsTypeChangesAndCounts(t *testing.T) {
	base := &models.ScanSnapshot{
		ID: "b", RootPath: "/v", TotalBytes: 30,
		Root: &models.FileNode{Name: "v", IsDir: true, Size: 30, Children: []*models.FileNode{
			{Name: "keep.txt", Size: 10, Mtime: 1},
			{Name: "becomes_dir", Size: 5, Mtime: 1},
			{Name: "gone", IsDir: true, Size: 15, Files: 2, Children: []*models.FileNode{
				{Name: "a", Size: 7}, {Name: "b", Size: 8},
			}},
		}},
	}
	target := &models.ScanSnapshot{
		ID: "t", RootPath: "/v", TotalBytes: 22,
		Root: &models.FileNode{Name: "v", IsDir: true, Size: 22, Children: []*models.FileNode{
			{Name: "keep.txt", Size: 12, Mtime: 2},
			{Name: "becomes_dir", IsDir: true, Size: 10, Files: 1, Children: []*models.FileNode{
				{Name: "inner", Size: 10},
			}},
		}},
	}

	r := DiffSnapshots(base, target)
	if r.ModifiedCount != 1 || r.ModifiedFiles[0].Path != "/v/keep.txt" || r.ModifiedFiles[0].SizeDiff != 2 {
		t.Errorf("modified = %d %+v", r.ModifiedCount, r.ModifiedFiles)
	}
	// "gone" (a, b) + file "becomes_dir" removed
	if r.DeletedCount != 3 {
		t.Errorf("deleted count = %d, want 3", r.DeletedCount)
	}
	if r.DeletedFiles[0].Path != "/v/gone/b" {
		t.Errorf("largest deletion should rank first, got %+v", r.DeletedFiles[0])
	}
	if r.CreatedCount != 1 || r.CreatedFiles[0].Path != "/v/becomes_dir/inner" {
		t.Errorf("created = %d %+v", r.CreatedCount, r.CreatedFiles)
	}
	if r.ShrinkingCount != 1 || r.ShrinkingDirs[0].Path != "/v" {
		t.Errorf("root should be shrinking: %+v", r.ShrinkingDirs)
	}
}

func TestDiffSnapshotsTopKBound(t *testing.T) {
	n := DiffTopK*3 + 7
	target := &models.FileNode{Name: "v", IsDir: true}
	for i := 0; i < n; i++ {
		target.Children = append(target.Children, &models.FileNode{Name: fmt.Sprintf("f%05d", i), Size: int64(i)})
	}
	r := DiffSnapshots(
		&models.ScanSnapshot{RootPath: "/v", Root: &models.FileNode{Name: "v", IsDir: true}},
		&models.ScanSnapshot{RootPath: "/v", Root: target},
	)
	if r.CreatedCount != int64(n) {
		t.Fatalf("count must be exact: %d vs %d", r.CreatedCount, n)
	}
	if len(r.CreatedFiles) != DiffTopK {
		t.Fatalf("list must be bounded to %d, got %d", DiffTopK, len(r.CreatedFiles))
	}
	if r.CreatedFiles[0].NewSize != int64(n-1) || r.CreatedFiles[DiffTopK-1].NewSize != int64(n-DiffTopK) {
		t.Errorf("top-K ranking wrong: first=%d last=%d", r.CreatedFiles[0].NewSize, r.CreatedFiles[DiffTopK-1].NewSize)
	}
}
