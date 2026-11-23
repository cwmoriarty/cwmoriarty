//go:build darwin

package dsm

import (
	"bytes"
	"syscall"
)

func detectFilesystemTypeDarwin(stat *syscall.Statfs_t) string {
	var raw [len(stat.Fstypename)]byte
	for i, c := range stat.Fstypename {
		raw[i] = byte(c)
	}
	if idx := bytes.IndexByte(raw[:], 0); idx >= 0 {
		return string(raw[:idx])
	}
	return string(raw[:])
}

func detectPlatformFS(mountPath string, stat *syscall.Statfs_t) string {
	if s := detectFilesystemTypeDarwin(stat); s != "" {
		return s
	}
	return detectFilesystemTypeFromProc(mountPath)
}
