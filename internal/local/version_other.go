//go:build !darwin && !linux && !windows

package local

func handleVersion(uintptr) fileVersion { return fileVersion{} }
func versionedVolume(uintptr) bool      { return false }
