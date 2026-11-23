package dsm

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"syndirstat/internal/models"
)

// DiscoverVolumes scans the host system for Synology volumes (/volume*) or OS mount points
func DiscoverVolumes() []models.VolumeInfo {
	volumes := []models.VolumeInfo{}

	// Check /volume1 ... /volume32 standard Synology mount locations
	for i := 1; i <= 32; i++ {
		volPath := fmt.Sprintf("/volume%d", i)
		if fi, err := os.Stat(volPath); err == nil && fi.IsDir() {
			vol := inspectVolume(volPath, fmt.Sprintf("Volume %d", i), true, true)
			volumes = append(volumes, vol)
		}
	}

	// Check /volumeUSB*
	for i := 1; i <= 8; i++ {
		volPath := fmt.Sprintf("/volumeUSB%d", i)
		if fi, err := os.Stat(volPath); err == nil && fi.IsDir() {
			vol := inspectVolume(volPath, fmt.Sprintf("USB %d", i), true, true)
			volumes = append(volumes, vol)
		}
	}

	// If no Synology volumes were found (e.g., running on macOS/Linux development box)
	if len(volumes) == 0 {
		macData := "/System/Volumes/Data"
		if fi, err := os.Stat(macData); err == nil && fi.IsDir() {
			volumes = append(volumes, inspectVolume(macData, "Data Volume", false, false))
		}

		if home, err := os.UserHomeDir(); err == nil {
			volumes = append(volumes, inspectVolume(home, fmt.Sprintf("Home (%s)", filepath.Base(home)), false, false))
		}

		volumes = append(volumes, inspectVolume("/", "Root (/)", false, false))
	}

	return volumes
}

// GetVolumeCapacity returns capacity metrics for the mount containing path
func GetVolumeCapacity(path string) models.VolumeInfo {
	return inspectVolume(path, filepath.Base(path), isSynologyOS(), false)
}

func isSynologyOS() bool {
	if _, err := os.Stat("/etc/synoinfo.conf"); err == nil {
		return true
	}
	if _, err := os.Stat("/usr/syno"); err == nil {
		return true
	}
	return false
}

func inspectVolume(mountPath, name string, isSyno bool, includeShares bool) models.VolumeInfo {
	cleanPath := filepath.Clean(mountPath)
	info := models.VolumeInfo{
		ID:         filepath.Base(cleanPath),
		Name:       name,
		MountPath:  cleanPath,
		IsSynology: isSyno,
		Shares:     []models.SharedFolder{},
	}

	var stat syscall.Statfs_t
	if err := syscall.Statfs(cleanPath, &stat); err == nil {
		blockSize := uint64(stat.Bsize)
		info.TotalBytes = stat.Blocks * blockSize
		info.FreeBytes = stat.Bavail * blockSize
		if stat.Blocks >= stat.Bfree {
			info.UsedBytes = (stat.Blocks - stat.Bfree) * blockSize
		}
		if usable := info.UsedBytes + info.FreeBytes; usable > 0 {
			info.PercentUsed = float64(info.UsedBytes) / float64(usable) * 100.0
		} else if info.TotalBytes > 0 {
			info.PercentUsed = float64(info.UsedBytes) / float64(info.TotalBytes) * 100.0
		}
		if info.PercentUsed > 100 {
			info.PercentUsed = 100
		}
		info.FilesystemType = detectPlatformFS(cleanPath, &stat)
	} else {
		info.FilesystemType = "unknown"
	}

	// Detect top-level Synology shared folders only at volume root
	if includeShares && (isSyno || strings.HasPrefix(cleanPath, "/volume")) {
		entries, err := os.ReadDir(cleanPath)
		if err == nil {
			for _, entry := range entries {
				if entry.IsDir() && !strings.HasPrefix(entry.Name(), "@") {
					info.Shares = append(info.Shares, models.SharedFolder{
						Name:      entry.Name(),
						Path:      filepath.Join(cleanPath, entry.Name()),
						IsRecycle: entry.Name() == "#recycle",
					})
				}
			}
		}
	}

	return info
}

// detectFilesystemTypeFromProc finds the longest matching mount point prefix in /proc/mounts.
func detectFilesystemTypeFromProc(targetPath string) string {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return "unknown"
	}
	defer f.Close()

	cleanTarget := filepath.Clean(targetPath)
	bestLen := -1
	bestType := "unknown"

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		mountPoint := strings.ReplaceAll(fields[1], `\040`, " ")
		if cleanTarget == mountPoint || mountPoint == "/" || strings.HasPrefix(cleanTarget, mountPoint+"/") {
			if len(mountPoint) > bestLen {
				bestLen = len(mountPoint)
				bestType = fields[2]
			}
		}
	}
	return bestType
}
