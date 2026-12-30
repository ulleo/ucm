package library

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrateViewerKeepsBookIdentityAfterPublish(t *testing.T) {
	desktop, paths, profile := previousDesktop(t)
	if err := os.Mkdir(paths.Kavita, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(paths.Database)
	if err != nil {
		t.Fatal(err)
	}
	legacy := &Service{path: paths.Database, identity: info, current: paths}
	src, err := NewViewer(legacy, filepath.Join(filepath.Dir(profile), "viewer"))
	if err != nil {
		t.Fatal(err)
	}
	before := src.scope()
	if before.TargetID == "" || before.pathID("book.cbz") == "" {
		t.Fatal("未建立原书库绑定")
	}
	first := src.bindings[0]
	first.Scan = 5
	first.Paths = map[string]string{"book.cbz": "book"}
	first.Removed = map[string]int64{"other.cbz": 4}
	offline, differentPath, differentFile := first, first, first
	offline.Target, offline.TargetKey, offline.TargetID = filepath.Join(paths.Kavita, "missing"), "offline", "other"
	differentPath.Database += ".previous"
	differentFile.DatabaseKey += ".previous"
	want := []viewerRecord{first, offline, differentPath, differentFile}
	if err := src.save(want); err != nil {
		t.Fatal(err)
	}
	original, err := digest(filepath.Join(src.dir, "libraries.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepareDesktop(desktop); err != nil {
		t.Fatal(err)
	}
	dst, err := NewViewer(desktop, filepath.Join(filepath.Dir(desktop.settingsFile), "viewer"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.Resume(); err != nil {
		t.Fatal(err)
	}
	after := dst.scope()
	if before.WorkspaceID != after.WorkspaceID || before.TargetID != after.TargetID || before.pathID("book.cbz") != after.pathID("book.cbz") {
		t.Fatal("迁移后无法沿用设备上的阅读记录")
	}
	want[0].Database, want[0].DatabaseKey = viewerLocation(desktop.Settings().Database, false, nil)
	want[1].Database, want[1].DatabaseKey = want[0].Database, want[0].DatabaseKey
	if got, err := digest(filepath.Join(src.dir, "libraries.json")); err != nil || original != got || !reflect.DeepEqual(dst.bindings, want) {
		t.Fatal("应仅调整原路径与身份同时匹配的绑定，保留旧目录原件")
	}
}

func TestMigrateViewerWithoutWorkspace(t *testing.T) {
	old, stage, final := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "ucm")
	migrate := func() error { return migrateViewer(old, stage, final, "", "") }
	if err := migrate(); err != nil {
		t.Fatal(err)
	}
	src, err := NewViewerSettings(filepath.Join(old, "viewer"))
	if err != nil {
		t.Fatal(err)
	}
	config := map[string]any{
		"Enabled": true, "Salt": make([]byte, 16), "Verifier": make([]byte, 32),
		"Root": []byte("root"), "Sealed": []byte("sealed"),
		"Grants": []any{map[string]any{"Device": map[string]string{"id": "tablet"}, "Digest": "digest"}},
	}
	if err := src.SaveRemote(config); err != nil {
		t.Fatal(err)
	}
	if err := src.saveJSON("libraries.json", []viewerRecord{{Database: "db", DatabaseKey: "key", WorkspaceID: "id"}}); err != nil {
		t.Fatal(err)
	}
	if err := src.SaveViewerCheck(time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{false, true} {
		if err := src.SaveViewerAPK(preview, []byte(viewerAPKName(preview)), []byte("manifest")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src.dir, "unknown"), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := migrate(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(stage, "viewer")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != len(viewerFiles) {
		t.Fatal("仅迁移白名单中的文件", err)
	}
	for _, name := range viewerFiles {
		a, b := filepath.Join(src.dir, name), filepath.Join(dir, name)
		original, err := os.ReadFile(a)
		if err != nil {
			t.Fatal(err)
		}
		copied, err := os.ReadFile(b)
		if err != nil || !bytes.Equal(original, copied) {
			t.Fatal("迁移后文件丢失或内容改变", name, err)
		}
		x, err := os.Stat(a)
		if err != nil {
			t.Fatal(err)
		}
		y, err := os.Stat(b)
		if err != nil || os.SameFile(x, y) {
			t.Fatal("必须是独立副本", name, err)
		}
	}
}

func TestMigrateViewerRejectsInvalidFilesAndRedirects(t *testing.T) {
	for _, kind := range []string{"old-dir", "stage-dir", "symlink", "hardlink", "settings", "bindings", "cache"} {
		t.Run(kind, func(t *testing.T) {
			old, stage, outside := t.TempDir(), t.TempDir(), t.TempDir()
			dir := filepath.Join(old, "viewer")
			if kind != "old-dir" {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			remote := filepath.Join(dir, "remote.json")
			other := filepath.Join(outside, "remote.json")
			if err := os.WriteFile(other, []byte(`{"Enabled":false}`), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "old-dir":
				err = os.Symlink(outside, dir)
			case "stage-dir":
				if err := os.WriteFile(remote, []byte(`{"Enabled":false}`), 0600); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(t.TempDir(), filepath.Join(stage, "viewer"))
			case "symlink":
				err = os.Symlink(other, remote)
			case "hardlink":
				err = os.Link(other, remote)
			case "settings":
				err = os.WriteFile(remote, []byte("{}"), 0600)
			case "bindings":
				err = os.WriteFile(filepath.Join(dir, "libraries.json"), []byte("[{}]"), 0600)
			case "cache":
				err = os.WriteFile(filepath.Join(dir, viewerAPK), []byte("not apk"), 0600)
			}
			if err != nil {
				switch kind {
				case "old-dir", "stage-dir", "symlink", "hardlink":
					t.Skip(err)
				default:
					t.Fatal(err)
				}
			}
			if migrateViewer(old, stage, filepath.Join(t.TempDir(), "ucm"), "", "") == nil {
				t.Fatal("接受了异常文件或重定向目录")
			}
		})
	}
}
