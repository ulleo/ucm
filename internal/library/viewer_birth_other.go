//go:build unix && !darwin

package library

import "golang.org/x/sys/unix"

func viewerBirth(*unix.Stat_t) int64 { return 0 }
