package local

import "golang.org/x/sys/unix"

func supportsFileVersions(fs *unix.Statfs_t) bool {
	name := unix.ByteSliceToString(fs.Fstypename[:])
	return fs.Flags&unix.MNT_LOCAL != 0 && (name == "apfs" || name == "hfs")
}
