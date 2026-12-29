//go:build unix

package library

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func viewerFileID(f *os.File) (identity, change string) {
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Ino == 0 {
		return "", ""
	}
	return fmt.Sprintf("%d.%d.%d", st.Dev, st.Ino, viewerBirth(&st)), fmt.Sprint(st.Ctim.Nano())
}
