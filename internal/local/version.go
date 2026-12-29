package local

import (
	"os"
	"time"
)

type fileVersion struct {
	device, id, links uint64
	size              int64
	mode              uint32
	modified, changed time.Time
}

// FileSnapshot identifies a single-link file on a volume with reliable change
// times. It holds no open handle. The zero value never matches.
type FileSnapshot struct {
	version fileVersion
	before  int64
}

func SnapshotFile(f *os.File, before int64) (FileSnapshot, bool) {
	v, ok := versionOf(f, before)
	if !ok || v.links != 1 {
		return FileSnapshot{}, false
	}
	return FileSnapshot{version: v, before: before}, true
}

func (s FileSnapshot) Matches(f *os.File) bool {
	if s.before == 0 || time.Now().Unix() < s.before {
		return false
	}
	v, ok := versionOf(f, s.before)
	return ok && v == s.version
}

// MatchesPath is only for reusing metadata during a directory walk.
// The caller must independently check the file before reading or replacing it.
func (s FileSnapshot) MatchesPath(path string) bool {
	return s.before > 0 && time.Now().Unix() >= s.before && s.matchesPath(path)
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
