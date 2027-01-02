package library

import (
	"os"

	"golang.org/x/sys/unix"
)

func ehRename(from, to *os.File, old, name string, directory bool) error {
	return unix.Renameat2(int(from.Fd()), old, int(to.Fd()), name, unix.RENAME_NOREPLACE)
}
