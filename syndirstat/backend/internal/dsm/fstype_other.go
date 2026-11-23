//go:build !darwin

package dsm

import "syscall"

func detectPlatformFS(mountPath string, _ *syscall.Statfs_t) string {
	return detectFilesystemTypeFromProc(mountPath)
}
