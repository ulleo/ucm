package library

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ehSidecarID(root *os.Root, name string) string {
	f, err := ehOpenOwned(root, name, false)
	if err != nil {
		return ""
	}
	defer f.Close()
	id, _ := viewerFileID(f)
	return id
}

func ehCanReceive(root, parent string) bool {
	for _, path := range []string{root, parent} {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return false
		}
		// FILE_APPEND_DATA is FILE_ADD_SUBDIRECTORY on directories.
		access := uint32(windows.FILE_APPEND_DATA)
		if path == parent {
			access |= windows.FILE_WRITE_DATA
		} // sibling ownership journal
		h, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			return false
		}
		windows.CloseHandle(h)
	}
	return true
}

func ehRoom(path string, bytes uint64) bool {
	name, err := windows.UTF16PtrFromString(path)
	var free uint64
	return err != nil || windows.GetDiskFreeSpaceEx(name, &free, nil, nil) != nil || free >= bytes
}

// Rename relative to both of the already verified, open directories. Leave
// ReplaceIfExists clear even if the colliding directory is completely empty.
func ehRename(from, to *os.File, old, name string, directory bool) error {
	source, err := windows.NewNTUnicodeString(old)
	if err != nil {
		return err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(from.Fd()), ObjectName: source}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var io windows.IO_STATUS_BLOCK
	var handle windows.Handle
	options := uint32(windows.FILE_OPEN_REPARSE_POINT | windows.FILE_NON_DIRECTORY_FILE)
	if directory {
		options = windows.FILE_OPEN_REPARSE_POINT | windows.FILE_DIRECTORY_FILE
	}
	if err := windows.NtCreateFile(&handle, windows.DELETE|windows.FILE_READ_ATTRIBUTES, &oa, &io, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		options, 0, 0); err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	var rename struct {
		Replace uint32
		Root    windows.Handle
		Length  uint32
		Name    [256]uint16
	}
	rename.Root = windows.Handle(to.Fd())
	dest, err := windows.UTF16FromString(name)
	if err != nil || len(dest) > len(rename.Name) {
		return windows.ERROR_INVALID_NAME
	}
	rename.Length = uint32((len(dest) - 1) * 2)
	copy(rename.Name[:], dest)
	// A one-digit GID still requires a full FILE_RENAME_INFORMATION buffer.
	size := uint32(unsafe.Sizeof(rename))
	return windows.NtSetInformationFile(handle, &io, (*byte)(unsafe.Pointer(&rename)), size, windows.FileRenameInformation)
}
