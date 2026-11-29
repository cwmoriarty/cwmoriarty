package dsm

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// unescapeMountField decodes the octal escapes used in /proc/mounts (space, tab, newline, backslash).
func unescapeMountField(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// ParseMountPoints extracts the set of mount point paths from /proc/mounts-formatted data.
func ParseMountPoints(r io.Reader) map[string]struct{} {
	set := make(map[string]struct{})
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			set[filepath.Clean(unescapeMountField(fields[1]))] = struct{}{}
		}
	}
	return set
}

// MountPoints returns the host's mount points. ok is false where /proc/mounts does not
// exist (macOS development hosts), in which case callers fall back to st_dev checks.
//
// Mount points, not st_dev, are the correct filesystem boundary on Synology: every
// shared folder is a Btrfs subvolume with its own device number but lives on the same
// mounted volume.
func MountPoints() (map[string]struct{}, bool) {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, false
	}
	defer f.Close()
	return ParseMountPoints(f), true
}

// IsMountRoot reports whether path is the root of a mounted filesystem.
func IsMountRoot(path string) bool {
	clean := filepath.Clean(path)
	if clean == "/" {
		return true
	}
	if mounts, ok := MountPoints(); ok {
		_, isMount := mounts[clean]
		return isMount
	}
	var st, parent syscall.Stat_t
	if syscall.Stat(clean, &st) != nil || syscall.Stat(filepath.Dir(clean), &parent) != nil {
		return false
	}
	return st.Dev != parent.Dev
}
