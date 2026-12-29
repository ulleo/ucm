package library_test

import "golang.org/x/sys/windows"

var webPVolumeFailures = map[string]error{
	"quota":       windows.ERROR_DISK_QUOTA_EXCEEDED,
	"unavailable": windows.ERROR_DEV_NOT_EXIST,
}
