//go:build unix

package library

import (
	"errors"
	"syscall"
)

func webPVolumeError(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) ||
		errors.Is(err, syscall.ENODEV) || errors.Is(err, syscall.ENXIO)
}
