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

// device: the file system a path lies on (false — unknown): a folder mounted into the data folder (a NAS share)
// is another one
func device(path string) (uint64, bool) {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return 0, false
	}
	return uint64(st.Dev), true
}
