//go:build unix

package core

import "syscall"

// freeSpace: the bytes free for us on the file system holding dir (0 — unknown)
func freeSpace(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
