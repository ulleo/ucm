package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEHRenameSingleDigitGID(t *testing.T) {
	root := t.TempDir()
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, name := range []string{"first", "second"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ehRename(dir, dir, "first", "3", true); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(root, "3"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ehRename(dir, dir, "second", "3", true); err == nil {
		t.Fatal("replaced an existing empty directory")
	}
	after, err := os.Stat(filepath.Join(root, "3"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("original directory changed", err)
	}
}
