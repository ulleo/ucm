package library

import "golang.org/x/sys/unix"

func viewerBirth(s *unix.Stat_t) int64 { return s.Btim.Nano() }
