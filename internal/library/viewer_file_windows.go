package library

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func viewerFileID(f *os.File) (identity, change string) {
	var info windows.ByHandleFileInformation
	h := windows.Handle(f.Fd())
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileIndexLow == 0 && info.FileIndexHigh == 0 {
		return "", ""
	}
	var basic struct {
		Created, Accessed, Written, Changed int64
		Attributes, Padding                 uint32
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil {
		return "", ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, basic.Created), fmt.Sprint(basic.Changed)
}
