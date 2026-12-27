package local

import "golang.org/x/sys/unix"

func supportsFileVersions(fs *unix.Statfs_t) bool {
	switch uint32(fs.Type) {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.TMPFS_MAGIC:
		return true
	}
	return false
}
