package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestEHLegacyChildSourceRole(t *testing.T) {
	for _, format := range []string{"yaml", "backup"} {
		for _, role := range []string{"ordinary", "local", "alias", "offline"} {
			t.Run(format+"/"+role, func(t *testing.T) {
				root, download := t.TempDir(), t.TempDir()
				profile := filepath.Join(root, "desktop.yaml")
				p := Paths{Database: filepath.Join(root, "prior.db"), Download: download}
				if role == "alias" {
					p.Download = filepath.Join(t.TempDir(), "alias")
					if err := os.Symlink(download, p.Download); err != nil {
						t.Skip(err)
					}
				}
				if err := createDatabase(p); err != nil {
					t.Fatal(err)
				}
				sources := []string{p.Download, filepath.Join(p.Download, "31"), filepath.Join(p.Download, "42-普通")}
				if role != "ordinary" {
					sources = append(sources, filepath.Join(p.Download, "四季"))
				}
				for _, folder := range sources[1:] {
					if role == "offline" && filepath.Base(folder) == "四季" {
						continue
					}
					if err := os.Mkdir(folder, 0700); err != nil {
						t.Fatal(err)
					}
				}
				s := NewDesktop(nil, profile)
				if format == "yaml" {
					data, err := yaml.Marshal(map[string]any{
						"desktop": true, "paths": p, "resolved_download_roots": true,
						"protected_sources": sources, "protected_downloads": []string{p.Download},
					})
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(profile, data, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					settings := backupSettings{Paths: p, Sources: sources, Downloads: []string{p.Download}}
					var archive bytes.Buffer
					if err := writeBackupArchive(&archive, bytes.NewReader(archiveFixture(t)), settings); err != nil {
						t.Fatal(err)
					}
					file := filepath.Join(root, "legacy.ucm-backup")
					if err := os.WriteFile(file, archive.Bytes(), 0600); err != nil {
						t.Fatal(err)
					}
					view, err := s.PreviewBackup(file)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := s.ImportBackup(file, view.Fingerprint, view.Paths); err != nil {
						t.Fatal(err)
					}
				}
				for range 2 {
					s = NewDesktop(nil, profile)
					if _, err := NewViewer(s, filepath.Join(root, "viewer")); err != nil {
						t.Fatal(err)
					}
					if _, err := s.Resume(); err != nil {
						t.Fatal(err)
					}
					if _, err := EHSource(s); (err == nil) != (role == "ordinary") {
						t.Error("旧版来源历史未区分普通画廊和独立本地目录", err)
					}
					if _, err := s.Configure(Setup{Mode: "save", Paths: s.Settings()}); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestEHBackupLegacySourceHistory(t *testing.T) {
	// The original v1 schema predates the separate list of local roots.
	// Compare its exact JSON shape before using the normal archive helpers.
	type legacySettings struct {
		Paths     Paths    `json:"paths"`
		Delay     float64  `json:"delay"`
		Sources   []string `json:"protected_sources"`
		Downloads []string `json:"protected_downloads"`
		Pending   []string `json:"pending_roots,omitempty"`
	}
	download := t.TempDir()
	old := legacySettings{Paths: Paths{Database: filepath.Join(t.TempDir(), "old.db"), Download: download},
		Delay: 1.25, Sources: []string{download, t.TempDir()}, Downloads: []string{download}}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var settings backupSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(settings)
	if err != nil || !bytes.Equal(encoded, data) {
		t.Fatal("旧版清单往返后新增了来源字段", err)
	}
	current := settings
	current.LocalRoots = []string{}
	encoded, err = json.Marshal(current)
	if err != nil || !bytes.Contains(encoded, []byte(`"protected_local_roots":[]`)) {
		t.Fatal("新版空本地来源历史未显式记录", err)
	}

	raw := archiveFixture(t)
	const password, cookie = "test-password", "session=synthetic"
	if err := settings.encryptCookie(cookie, password, fmt.Sprintf("%x", sha256.Sum256(raw))); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := writeBackupArchive(&archive, bytes.NewReader(raw), settings); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "legacy.ucm-backup")
	if err := os.WriteFile(path, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	if _, err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	view, err := s.PreviewBackup(path)
	if err != nil || !view.HasCookie {
		t.Fatal("旧版备份预览失败", err)
	}
	if _, err := s.RestoreBackupWithCookie(path, view.Fingerprint, "", view.Paths, password); err != nil {
		t.Fatal(err)
	}
	if s.NetworkSettings().Cookie != cookie || s.Settings().Download != download || s.Settings().Network.Delay != old.Delay {
		t.Fatal("旧版备份恢复不完整")
	}
}
