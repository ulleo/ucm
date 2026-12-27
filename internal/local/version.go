package local

import (
	"os"
	"time"
)

type fileVersion struct {
	device, id        uint64
	size              int64
	mode              uint32
	modified, changed time.Time
}

// Query the opened file and its own volume. A scan root can contain other
// mounts, and the path may already refer to a different file.
func versionOf(f *os.File, before int64) (fileVersion, bool) {
	conn, err := f.SyscallConn()
	if err != nil {
		return fileVersion{}, false
	}
	var v fileVersion
	var ok bool
	err = conn.Control(func(fd uintptr) {
		v = handleVersion(fd)
		ok = v.validBefore(before) && versionedVolume(fd)
	})
	return v, err == nil && ok
}

func (v fileVersion) validBefore(before int64) bool {
	// Preserve full precision for comparisons, but exclude the whole preview
	// second. HFS can report both timestamps with one-second resolution.
	m, c := v.modified.Unix(), v.changed.Unix()
	return v.device != 0 && v.id != 0 && v.size >= 0 && v.mode != 0 &&
		m > 0 && m < before && c > 0 && c < before
}
