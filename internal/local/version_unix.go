//go:build darwin || linux

package local

import (
	"time"

	"golang.org/x/sys/unix"
)

func handleVersion(fd uintptr) fileVersion {
	var st unix.Stat_t
	if unix.Fstat(int(fd), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink == 0 {
		return fileVersion{}
	}
	return fileVersion{
		device:   uint64(st.Dev),
		id:       st.Ino,
		size:     st.Size,
		mode:     uint32(st.Mode),
		modified: time.Unix(st.Mtim.Unix()),
		changed:  time.Unix(st.Ctim.Unix()),
	}
}

func versionedVolume(fd uintptr) bool {
	var fs unix.Statfs_t
	return unix.Fstatfs(int(fd), &fs) == nil && supportsFileVersions(&fs)
}
