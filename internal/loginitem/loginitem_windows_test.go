package loginitem

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

type fakeRunKey map[string]string

func (key fakeRunKey) GetStringValue(name string) (string, uint32, error) {
	value, ok := key[name]
	if !ok {
		return "", 0, registry.ErrNotExist
	}
	return value, registry.SZ, nil
}

func (key fakeRunKey) DeleteValue(name string) error {
	delete(key, name)
	return nil
}

func (key fakeRunKey) SetStringValue(name, value string) error {
	key[name] = value
	return nil
}

func TestWindowsLoginItem(t *testing.T) {
	key := fakeRunKey{"other": "unchanged"}
	if err := updateRun(key, ""); err != nil {
		t.Fatal(err)
	}
	for _, exe := range []string{`C:\测试 & 示例\ucm.exe`, `D:\ucm.exe`} {
		if err := updateRun(key, exe); err != nil {
			t.Fatal(err)
		}
		if key["com.ulleo.ucm.viewer"] != `"`+exe+`" --viewer-background` {
			t.Fatalf("unexpected command: %q", key[label])
		}
	}
	if err := updateRun(key, ""); err != nil || len(key) != 1 || key["other"] != "unchanged" {
		t.Fatalf("remove: %v %v", key, err)
	}
	if err := updateRun(key, `C:\`+strings.Repeat("📚", 125)+`\ucm.exe`); err == nil || len(key) != 1 {
		t.Fatal("registered an overlong command")
	}
	const other = `"C:\other.exe" --extra "x" --viewer-background`
	key[label] = other
	for _, exe := range []string{`C:\ucm.exe`, ""} {
		if err := updateRun(key, exe); !errors.Is(err, errConflict) || key[label] != other {
			t.Fatalf("existing value changed: %v %v", key, err)
		}
	}
}
