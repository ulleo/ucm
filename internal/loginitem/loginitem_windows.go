package loginitem

import (
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

const run = `Software\Microsoft\Windows\CurrentVersion\Run`

func setLoginItem(exe string, _ func(string) error) error {
	const access = registry.QUERY_VALUE | registry.SET_VALUE
	var key registry.Key
	var err error
	if exe == "" {
		key, err = registry.OpenKey(registry.CURRENT_USER, run, access)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
	} else {
		key, _, err = registry.CreateKey(registry.CURRENT_USER, run, access)
	}
	if err != nil {
		return err
	}
	defer key.Close()
	return updateRun(key, exe)
}

type runKey interface {
	GetStringValue(string) (string, uint32, error)
	SetStringValue(string, string) error
	DeleteValue(string) error
}

func updateRun(key runKey, exe string) error {
	const suffix = `" ` + BackgroundArg
	old, kind, err := key.GetStringValue(label)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		if exe == "" {
			return nil
		}
	case err != nil:
		return err
	default:
		path, quoted := strings.CutPrefix(old, `"`)
		path, argument := strings.CutSuffix(path, suffix)
		if kind != registry.SZ || !quoted || !argument || !filepath.IsAbs(path) || strings.Contains(path, `"`) {
			return errConflict
		}
		if exe == "" {
			return key.DeleteValue(label)
		}
	}
	command := `"` + exe + suffix
	if len(utf16.Encode([]rune(command))) > 260 {
		return errors.New("ucm 的路径过长，无法设置登录启动。")
	}
	if old == command {
		return nil
	}
	return key.SetStringValue(label, command)
}
