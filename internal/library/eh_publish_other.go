//go:build unix && !linux && !darwin

package library

import (
	"errors"
	"os"
)

func ehRename(from, to *os.File, old, name string, directory bool) error {
	return errors.New("当前平台不支持独占追加目录。")
}
