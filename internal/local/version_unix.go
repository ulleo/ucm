//go:build darwin || linux

package local

import (
	"time"

	"golang.org/x/sys/unix"
)

func handleVersion(fd uintptr) fileVersion {
	var st unix.Stat_t
	if unix.Fstat(int(fd), &st) != nil {
		return fileVersion{}
	}
	return statVersion(&st)
}

func statVersion(st *unix.Stat_t) fileVersion {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink == 0 {
		return fileVersion{}
	}
	return fileVersion{
		device:   uint64(st.Dev),
		id:       st.Ino,
		links:    uint64(st.Nlink),
		size:     st.Size,
		mode:     uint32(st.Mode),
		modified: time.Unix(st.Mtim.Unix()),
		changed:  time.Unix(st.Ctim.Unix()),
	}
}

func (s FileSnapshot) matchesPath(path string) bool {
	// The snapshot was captured on a supported local volume. Check its
	// device and inode as well as both timestamps without reopening the ZIP.
	var st unix.Stat_t
	return unix.Lstat(path, &st) == nil && statVersion(&st) == s.version
}

func versionedVolume(fd uintptr) bool {
	var fs unix.Statfs_t
	return unix.Fstatfs(int(fd), &fs) == nil && supportsFileVersions(&fs)
}
