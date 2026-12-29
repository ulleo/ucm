package library

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

func webPVolumeError(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) ||
		errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED) || errors.Is(err, windows.ERROR_DEV_NOT_EXIST) ||
		errors.Is(err, windows.ERROR_DEVICE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_NOT_READY) ||
		errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.ENODEV)
}
