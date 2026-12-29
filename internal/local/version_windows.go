package local

import (
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (s FileSnapshot) matchesPath(path string) bool {
	// Directory listings don't include the NTFS change time.
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return s.Matches(f)
}

func handleVersion(fd uintptr) fileVersion {
	h := windows.Handle(fd)
	if kind, err := windows.GetFileType(h); err != nil || kind != windows.FILE_TYPE_DISK {
		return fileVersion{}
	}
	var info windows.ByHandleFileInformation
	const excluded = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_DEVICE |
		windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE
	if windows.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks == 0 ||
		info.FileAttributes&excluded != 0 {
		return fileVersion{}
	}
	// FILE_BASIC_INFO exposes ChangeTime, which os.FileInfo omits.
	var basic struct {
		Created, Accessed, Written, Changed int64
		Attributes, Padding                 uint32
	}
	err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)))
	if err != nil || basic.Attributes != info.FileAttributes {
		return fileVersion{}
	}
	return fileVersion{
		device:   uint64(info.VolumeSerialNumber),
		id:       uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
		links:    uint64(info.NumberOfLinks),
		size:     int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		mode:     info.FileAttributes,
		modified: fromFiletime(basic.Written),
		changed:  fromFiletime(basic.Changed),
	}
}

func versionedVolume(fd uintptr) bool {
	h := windows.Handle(fd)
	var fs [32]uint16
	err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs)))
	if err != nil || windows.UTF16ToString(fs[:]) != "NTFS" {
		return false
	}
	// A mapped network share can report NTFS but has no volume GUID.
	const volumeNameGUID = 0x1
	path := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &path[0], uint32(len(path)), volumeNameGUID)
		if err != nil {
			return false
		}
		if n < uint32(len(path)) {
			return strings.HasPrefix(windows.UTF16ToString(path[:n]), `\\?\Volume{`)
		}
		path = make([]uint16, n+1)
	}
}

// FILETIME counts 100 ns ticks since 1601. Split before scaling to avoid
// wrapping a far-future file date into the preview window.
func fromFiletime(ticks int64) time.Time {
	return time.Unix(ticks/10_000_000-11_644_473_600, ticks%10_000_000*100)
}
