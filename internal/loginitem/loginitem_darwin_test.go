package loginitem

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLaunchAgent(t *testing.T) {
	library, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(library, "LaunchAgents")
	path := filepath.Join(dir, agentName)
	check := func(destination string) error {
		if destination != dir {
			t.Fatalf("unexpected destination %q", destination)
		}
		return nil
	}
	if err := updateAgent(library, "", check); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("disabling created a directory")
	}
	for _, exe := range []string{`/测试 & <项目> "a b"/ucm.app/Contents/MacOS/ucm`, "/Applications/ucm.app/Contents/MacOS/ucm"} {
		if err := updateAgent(library, exe, check); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != "com.ulleo.ucm.viewer.plist" {
			t.Fatalf("unexpected items: %v %v", entries, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var item struct {
			Keys      []string  `xml:"dict>key"`
			Label     string    `xml:"dict>string"`
			Args      []string  `xml:"dict>array>string"`
			RunAtLoad *struct{} `xml:"dict>true"`
		}
		if xml.Unmarshal(data, &item) != nil || item.Label != label || item.RunAtLoad == nil ||
			!slices.Equal(item.Keys, []string{"Label", "ProgramArguments", "RunAtLoad"}) ||
			!slices.Equal(item.Args, []string{exe, "--viewer-background"}) {
			t.Fatalf("invalid login agent: %s", data)
		}
	}
	blocked := errors.New("protected")
	if err := updateAgent(library, "", func(string) error { return blocked }); !errors.Is(err, blocked) {
		t.Fatalf("protected removal: %v", err)
	}
	if err := updateAgent(library, "", check); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("login item not removed")
	}
}

func TestAgentRefusesProtectedOrRedirectedDirectory(t *testing.T) {
	library := t.TempDir()
	dir := filepath.Join(library, "LaunchAgents")
	blocked := errors.New("protected")
	if err := updateAgent(library, "/ucm", func(string) error { return blocked }); !errors.Is(err, blocked) {
		t.Fatalf("protected directory: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("created protected directory")
	}
	source := t.TempDir()
	if err := os.Symlink(source, dir); err != nil {
		t.Fatal(err)
	}
	if err := updateAgent(library, "/ucm", func(string) error { return nil }); err == nil {
		t.Fatal("accepted redirected destination")
	}
	if files, err := os.ReadDir(source); err != nil || len(files) != 0 {
		t.Fatalf("source changed: %v %v", files, err)
	}
}

func TestAgentKeepsUnrelatedFiles(t *testing.T) {
	library := t.TempDir()
	dir := filepath.Join(library, "LaunchAgents")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other, path := filepath.Join(dir, "other.plist"), filepath.Join(dir, agentName)
	if err := os.WriteFile(other, agentData("/other"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"custom", "symlink", "hardlink"} {
		var err error
		switch mode {
		case "custom":
			err = os.WriteFile(path, []byte("unrelated"), 0600)
		case "symlink":
			err = os.Symlink(other, path)
		case "hardlink":
			err = os.Link(other, path)
		}
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, exe := range []string{"/ucm", ""} {
			if err := updateAgent(library, exe, func(string) error { return nil }); !errors.Is(err, errConflict) {
				t.Fatalf("%s conflict: %v", mode, err)
			}
			if after, err := os.Lstat(path); err != nil || !os.SameFile(info, after) {
				t.Fatal("replaced an unrelated file")
			}
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(other); err != nil || !bytes.Equal(data, agentData("/other")) {
		t.Fatal("unrelated login item changed")
	}
}
