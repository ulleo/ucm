//go:build unix

package library

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Closing an additional descriptor for SQLite's shared-memory file on
// POSIX could release locks held by the live connection. Use lstat only.
func ehSidecarID(root *os.Root, name string) string {
	var st unix.Stat_t
	if unix.Lstat(filepath.Join(root.Name(), name), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Ino == 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", st.Dev, st.Ino, viewerBirth(&st))
}

// Staging is outside the download tree. A mount point with no sibling on
// its own volume cannot safely receive a whole directory by atomic rename.
func ehCanReceive(root, parent string) bool {
	var a, b unix.Stat_t
	return unix.Stat(root, &a) == nil && unix.Stat(parent, &b) == nil && a.Dev == b.Dev &&
		unix.Access(root, unix.W_OK|unix.X_OK) == nil && unix.Access(parent, unix.W_OK|unix.X_OK) == nil
}

func ehRoom(path string, bytes uint64) bool {
	var fs unix.Statfs_t
	// Network volumes do not always expose free space. The actual writes
	// still handle quota and out-of-space errors.
	if unix.Statfs(path, &fs) != nil || fs.Bsize <= 0 {
		return true
	}
	block := uint64(fs.Bsize)
	return uint64(fs.Bavail) >= (bytes+block-1)/block
}
