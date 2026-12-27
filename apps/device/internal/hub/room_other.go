//go:build !windows

package hub

import "golang.org/x/sys/unix"

// free is how many bytes this person may still write to the disk of a folder.
func free(folder string) (int64, error) {
	var is unix.Statfs_t
	err := unix.Statfs(folder, &is)
	return int64(is.Bavail) * int64(is.Bsize), err //nolint:gosec,unconvert // no disk has as many, and their kinds differ by system
}
