package db

import (
	"fmt"
	"sort"

	"syndirstat/internal/models"
)

// DiffTopK bounds how many entries each comparison category returns. Counts are exact;
// only the ranked lists are truncated, so large volumes never produce unbounded JSON.
const DiffTopK = 500

// topList keeps the best K items by a ranking function using amortized partial sorting.
type topList[T any] struct {
	k     int
	less  func(a, b T) bool // a ranks ahead of b
	items []T
}

func newTopList[T any](k int, less func(a, b T) bool) *topList[T] {
	return &topList[T]{k: k, less: less}
}

func (t *topList[T]) add(v T) {
	t.items = append(t.items, v)
	if len(t.items) >= 2*t.k {
		t.trim()
	}
}

func (t *topList[T]) trim() {
	sort.Slice(t.items, func(i, j int) bool { return t.less(t.items[i], t.items[j]) })
	if len(t.items) > t.k {
		t.items = t.items[:t.k]
	}
}

func (t *topList[T]) result() []T {
	t.trim()
	if t.items == nil {
		return []T{}
	}
	out := make([]T, len(t.items))
	copy(out, t.items)
	return out
}

type diffAcc struct {
	created, deleted, modified *topList[models.ChangedFile]
	growing, shrinking         *topList[models.ChangedDirectory]

	createdCount, deletedCount, modifiedCount int64
	growingCount, shrinkingCount              int64
}

func absInt(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func newDiffAcc() *diffAcc {
	return &diffAcc{
		created:   newTopList(DiffTopK, func(a, b models.ChangedFile) bool { return a.SizeDiff > b.SizeDiff }),
		deleted:   newTopList(DiffTopK, func(a, b models.ChangedFile) bool { return a.SizeDiff < b.SizeDiff }),
		modified:  newTopList(DiffTopK, func(a, b models.ChangedFile) bool { return absInt(a.SizeDiff) > absInt(b.SizeDiff) }),
		growing:   newTopList(DiffTopK, func(a, b models.ChangedDirectory) bool { return a.SizeDiff > b.SizeDiff }),
		shrinking: newTopList(DiffTopK, func(a, b models.ChangedDirectory) bool { return a.SizeDiff < b.SizeDiff }),
	}
}

// diffDir walks two matching directories in lockstep. Memory is bounded by one
// directory's child index at a time instead of a path map of every file on the volume.
func (a *diffAcc) diffDir(base, target *models.FileNode, path string) {
	if delta := target.Size - base.Size; delta != 0 {
		cd := models.ChangedDirectory{
			Path:     path,
			OldSize:  base.Size,
			NewSize:  target.Size,
			SizeDiff: delta,
			OldFiles: base.Files,
			NewFiles: target.Files,
		}
		if delta > 0 {
			a.growingCount++
			a.growing.add(cd)
		} else {
			a.shrinkingCount++
			a.shrinking.add(cd)
		}
	}

	baseIdx := make(map[string]*models.FileNode, len(base.Children))
	for _, c := range base.Children {
		baseIdx[c.Name] = c
	}

	for _, tc := range target.Children {
		childPath := models.JoinPath(path, tc.Name)
		bc, ok := baseIdx[tc.Name]
		if ok {
			delete(baseIdx, tc.Name)
		}
		switch {
		case !ok:
			a.addSubtree(tc, childPath, true)
		case bc.IsDir && tc.IsDir:
			a.diffDir(bc, tc, childPath)
		case !bc.IsDir && !tc.IsDir:
			if bc.Size != tc.Size || bc.Mtime != tc.Mtime {
				a.modifiedCount++
				a.modified.add(models.ChangedFile{
					Path:     childPath,
					Name:     tc.Name,
					Ext:      tc.Ext,
					OldSize:  bc.Size,
					NewSize:  tc.Size,
					SizeDiff: tc.Size - bc.Size,
					OldMtime: bc.Mtime,
					NewMtime: tc.Mtime,
					Change:   "modified",
				})
			}
		default: // a file became a directory or vice versa
			a.addSubtree(bc, childPath, false)
			a.addSubtree(tc, childPath, true)
		}
	}

	for name, bc := range baseIdx {
		a.addSubtree(bc, models.JoinPath(path, name), false)
	}
}

func (a *diffAcc) addSubtree(n *models.FileNode, path string, created bool) {
	if n.IsDir {
		for _, c := range n.Children {
			a.addSubtree(c, models.JoinPath(path, c.Name), created)
		}
		return
	}
	if created {
		a.createdCount++
		a.created.add(models.ChangedFile{
			Path: path, Name: n.Name, Ext: n.Ext,
			NewSize: n.Size, SizeDiff: n.Size, NewMtime: n.Mtime, Change: "created",
		})
		return
	}
	a.deletedCount++
	a.deleted.add(models.ChangedFile{
		Path: path, Name: n.Name, Ext: n.Ext,
		OldSize: n.Size, SizeDiff: -n.Size, OldMtime: n.Mtime, Change: "deleted",
	})
}

// DiffSnapshots compares two loaded snapshots.
func DiffSnapshots(base, target *models.ScanSnapshot) *models.ComparisonResult {
	acc := newDiffAcc()
	if base.Root != nil && target.Root != nil {
		acc.diffDir(base.Root, target.Root, target.RootPath)
	} else if target.Root != nil {
		acc.addSubtree(target.Root, target.RootPath, true)
	} else if base.Root != nil {
		acc.addSubtree(base.Root, base.RootPath, false)
	}

	return &models.ComparisonResult{
		BaseSnapshotID:     base.ID,
		BaseCreatedAt:      base.CreatedAt,
		TargetSnapshotID:   target.ID,
		TargetCreatedAt:    target.CreatedAt,
		Path:               target.RootPath,
		NetBytesDiff:       target.TotalBytes - base.TotalBytes,
		NetFilesDiff:       target.TotalFiles - base.TotalFiles,
		CreatedCount:       acc.createdCount,
		DeletedCount:       acc.deletedCount,
		ModifiedCount:      acc.modifiedCount,
		GrowingCount:       acc.growingCount,
		ShrinkingCount:     acc.shrinkingCount,
		CreatedFiles:       acc.created.result(),
		DeletedFiles:       acc.deleted.result(),
		ModifiedFiles:      acc.modified.result(),
		GrowingDirectories: acc.growing.result(),
		ShrinkingDirs:      acc.shrinking.result(),
	}
}

// CompareSnapshots loads two snapshots and diffs them.
func (d *Database) CompareSnapshots(baseID, targetID string) (*models.ComparisonResult, error) {
	base, err := d.GetSnapshot(baseID)
	if err != nil {
		return nil, fmt.Errorf("failed loading base snapshot: %w", err)
	}
	target, err := d.GetSnapshot(targetID)
	if err != nil {
		return nil, fmt.Errorf("failed loading target snapshot: %w", err)
	}
	return DiffSnapshots(base, target), nil
}
