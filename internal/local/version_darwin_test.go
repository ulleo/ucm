package local

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestVersionedVolume(t *testing.T) {
	for _, name := range []string{"hfs", "apfs", "smbfs", "exfat", "unknown"} {
		var fs unix.Statfs_t
		copy(fs.Fstypename[:], name)
		if supportsFileVersions(&fs) {
			t.Errorf("accepted nonlocal %s", name)
		}
		fs.Flags = unix.MNT_LOCAL | unix.MNT_RDONLY
		if supportsFileVersions(&fs) != (name == "hfs" || name == "apfs") {
			t.Errorf("wrong volume classification for local %s", name)
		}
	}
}
