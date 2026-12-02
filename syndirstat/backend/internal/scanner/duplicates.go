package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"syndirstat/internal/models"
)

const (
	quickHashChunkBytes = 4096
	maxDuplicateGroups  = 200
)

type dupCandidate struct {
	path  string
	name  string
	size  int64
	mtime int64
}

// FindDuplicates inspects a scanned snapshot tree and identifies groups of files
// with identical size and SHA-256 content on distinct physical inodes.
//
// Pipeline:
//  1. Group files >= minSizeBytes by exact byte size (zero disk I/O).
//  2. Filter out hardlinks pointing to the same (dev, ino) so shared blocks are not flagged.
//  3. Hash 4 KB head + 4 KB tail to discard non-matching candidates cheaply.
//  4. Stream full SHA-256 over remaining candidates using bounded workers.
func FindDuplicates(ctx context.Context, snap *models.ScanSnapshot, minSizeBytes int64) (*models.DuplicateReport, error) {
	started := time.Now()
	if minSizeBytes < 1 {
		minSizeBytes = 1 // Never treat 0-byte empty files as reclaimable duplicates
	}

	report := &models.DuplicateReport{
		MinSizeBytes: minSizeBytes,
		Groups:       []models.DuplicateGroup{},
	}
	if snap == nil || snap.Root == nil {
		return report, nil
	}
	report.SnapshotID = snap.ID
	report.RootPath = snap.RootPath

	bySize := make(map[int64][]dupCandidate)
	examined := 0

	var walk func(node *models.FileNode, path string)
	walk = func(node *models.FileNode, path string) {
		if !node.IsDir {
			if node.Size >= minSizeBytes {
				examined++
				bySize[node.Size] = append(bySize[node.Size], dupCandidate{
					path:  path,
					name:  node.Name,
					size:  node.Size,
					mtime: node.Mtime,
				})
			}
			return
		}
		for _, child := range node.Children {
			walk(child, models.JoinPath(path, child.Name))
		}
	}
	walk(snap.Root, snap.RootPath)
	report.FilesExamined = examined

	// Stage 2: Collect size-collision buckets and deduplicate hardlinks (same dev+ino).
	var sizeBuckets [][]dupCandidate
	for _, list := range bySize {
		if len(list) < 2 {
			continue
		}
		uniqueInodes := dedupeHardlinkCandidates(list)
		if len(uniqueInodes) >= 2 {
			sizeBuckets = append(sizeBuckets, uniqueInodes)
		}
	}

	// Process largest files first so if ctx is cancelled or capped we prioritize high-impact savings.
	sort.Slice(sizeBuckets, func(i, j int) bool {
		return sizeBuckets[i][0].size > sizeBuckets[j][0].size
	})

	var filesHashed atomic.Int64

	// Stage 3: Quick 4KB head+tail fingerprint for each size bucket.
	type hashJob struct {
		candidates []dupCandidate
	}
	var fullJobs []hashJob

	for _, bucket := range sizeBuckets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		quickMap := make(map[string][]dupCandidate, len(bucket))
		for _, c := range bucket {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			fp, err := quickFingerprint(c.path, c.size)
			if err != nil {
				continue // File deleted or unreadable since snapshot
			}
			filesHashed.Add(1)
			quickMap[fp] = append(quickMap[fp], c)
		}
		for _, group := range quickMap {
			if len(group) >= 2 {
				fullJobs = append(fullJobs, hashJob{candidates: group})
			}
		}
	}

	// Stage 4: Full SHA-256 verification across remaining collisions with bounded concurrency.
	workers := 4
	jobsCh := make(chan dupCandidate, 64)
	type hashedItem struct {
		cand dupCandidate
		hash string
	}
	resultsCh := make(chan hashedItem, 64)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for cand := range jobsCh {
				if ctx.Err() != nil {
					continue
				}
				h, err := fullSHA256(ctx, cand.path)
				if err != nil {
					continue
				}
				resultsCh <- hashedItem{cand: cand, hash: h}
			}
		}()
	}

	go func() {
		defer close(jobsCh)
		for _, job := range fullJobs {
			for _, cand := range job.candidates {
				if ctx.Err() != nil {
					return
				}
				// Files <= 2*quickHashChunkBytes were already hashed in full during quickFingerprint,
				// but hashing uniformly via fullSHA256 guarantees identical canonical SHA-256 hex output.
				jobsCh <- cand
			}
		}
	}()

	go func() {
		wg.Wait()
		close(resultsCh)
	}()

	byHash := make(map[string][]dupCandidate)
	for item := range resultsCh {
		byHash[item.hash] = append(byHash[item.hash], item.cand)
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	groups := make([]models.DuplicateGroup, 0, len(byHash))
	var totalReclaimable int64
	totalDupFiles := 0

	for h, cands := range byHash {
		if len(cands) < 2 {
			continue
		}
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].path < cands[j].path
		})
		size := cands[0].size
		reclaimable := size * int64(len(cands)-1)
		totalReclaimable += reclaimable
		totalDupFiles += len(cands) - 1

		files := make([]models.DuplicateFile, len(cands))
		for i, c := range cands {
			files[i] = models.DuplicateFile{
				Path:  c.path,
				Name:  c.name,
				Mtime: c.mtime,
			}
		}
		groups = append(groups, models.DuplicateGroup{
			Hash:             h[:16],
			Size:             size,
			ReclaimableBytes: reclaimable,
			Files:            files,
		})
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].ReclaimableBytes == groups[j].ReclaimableBytes {
			return groups[i].Hash < groups[j].Hash
		}
		return groups[i].ReclaimableBytes > groups[j].ReclaimableBytes
	})

	report.GroupsCount = len(groups)
	report.DuplicateFilesCount = totalDupFiles
	report.ReclaimableBytes = totalReclaimable
	report.FilesHashed = int(filesHashed.Load())
	report.DurationSecs = time.Since(started).Seconds()
	if len(groups) > maxDuplicateGroups {
		groups = groups[:maxDuplicateGroups]
	}
	report.Groups = groups
	return report, nil
}

func dedupeHardlinkCandidates(list []dupCandidate) []dupCandidate {
	seen := make(map[inodeKey]struct{}, len(list))
	out := make([]dupCandidate, 0, len(list))
	for _, c := range list {
		fi, err := os.Lstat(c.path)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() != c.size {
			continue
		}
		if sys := fi.Sys(); sys != nil {
			if st, ok := sys.(*syscall.Stat_t); ok && st.Nlink > 1 {
				key := inodeKey{dev: uint64(st.Dev), ino: uint64(st.Ino)}
				if _, exists := seen[key]; exists {
					continue
				}
				seen[key] = struct{}{}
			}
		}
		out = append(out, c)
	}
	return out
}

func quickFingerprint(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, quickHashChunkBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	h.Write(buf[:n])

	if size > quickHashChunkBytes {
		offset := size - quickHashChunkBytes
		if offset < quickHashChunkBytes {
			offset = quickHashChunkBytes
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return "", err
		}
		n2, err := io.ReadFull(f, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return "", err
		}
		h.Write(buf[:n2])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fullSHA256(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, 128*1024)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
