package dsm

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"syndirstat/internal/models"
)

// InspectBtrfs reads mount metadata for targetPath without requiring root privileges.
// On Linux/Synology DSM it inspects /proc/mounts for Btrfs mount options, compression,
// and subvolume details, and reconciles unaccounted volume space when scanning a mount root.
func InspectBtrfs(targetPath string, volInfo *models.VolumeInfo, scannedAllocated int64) *models.BtrfsInfo {
	cleanTarget := filepath.Clean(targetPath)
	info := &models.BtrfsInfo{}

	f, err := os.Open("/proc/mounts")
	if err == nil {
		defer f.Close()
		bestLen := -1
		var bestFS, bestMount, bestOpts string

		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 4 {
				continue
			}
			mountPoint := strings.ReplaceAll(fields[1], `\040`, " ")
			if cleanTarget == mountPoint || mountPoint == "/" || strings.HasPrefix(cleanTarget, mountPoint+"/") {
				if len(mountPoint) > bestLen {
					bestLen = len(mountPoint)
					bestMount = mountPoint
					bestFS = fields[2]
					bestOpts = fields[3]
				}
			}
		}

		if bestLen >= 0 {
			info.MountPoint = bestMount
			info.MountOptions = bestOpts
			if strings.EqualFold(bestFS, "btrfs") {
				info.IsBtrfs = true
				info.Compression = "none"
				for _, opt := range strings.Split(bestOpts, ",") {
					switch {
					case strings.HasPrefix(opt, "compress-force="):
						info.Compression = strings.TrimPrefix(opt, "compress-force=")
					case strings.HasPrefix(opt, "compress="):
						info.Compression = strings.TrimPrefix(opt, "compress=")
					case opt == "compress":
						info.Compression = "zlib"
					case strings.HasPrefix(opt, "subvol="):
						info.Subvolume = strings.TrimPrefix(opt, "subvol=")
					}
				}
			}
		}
	}

	// If scanning at an actual mount root, compute gap between OS-reported used bytes
	// and scanned physical allocation (captures Btrfs snapshots, metadata, or restricted folders).
	if volInfo != nil && volInfo.UsedBytes > 0 {
		isMountRoot := info.MountPoint == cleanTarget ||
			cleanTarget == "/" ||
			cleanTarget == "/System/Volumes/Data" ||
			(strings.HasPrefix(cleanTarget, "/volume") && !strings.Contains(strings.TrimPrefix(cleanTarget, "/"), "/"))
		if isMountRoot && int64(volInfo.UsedBytes) > scannedAllocated {
			info.UnaccountedGap = int64(volInfo.UsedBytes) - scannedAllocated
		}
	}

	return info
}
