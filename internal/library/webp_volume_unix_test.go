//go:build unix

package library_test

import "syscall"

var webPVolumeFailures = map[string]error{"unavailable": syscall.ENXIO}
