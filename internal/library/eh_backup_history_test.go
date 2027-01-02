package library_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestEHBackupPreservesLocalExportOwnership(t *testing.T) {
	for _, mode := range []string{"copy", "overwrite", "copy-shared", "overwrite-shared", "rollback", "already-shared"} {
		t.Run(mode, func(t *testing.T) {
			s, scope := ehSetup(t)
			a := applyExport(t, s, syntheticExport(t, 1))
			b := applyExport(t, s, syntheticExport(t, 2))
			before := readBytes(t, a.Path)
			shared := mode == "copy-shared" || mode == "overwrite-shared" || mode == "already-shared"
			other := library.Paths{Database: filepath.Join(t.TempDir(), "other.db"), Download: t.TempDir()}
			if mode == "already-shared" {
				other.Export = a.Path
			}
			if _, err := s.Configure(library.Setup{Mode: "create", Paths: other}); err != nil {
				t.Fatal(err)
			}
			incoming, _ := ehSetup(t)
			file := exportWorkspace(t, incoming)
			preview, err := s.PreviewBackup(file)
			if err != nil || preview.Current == nil {
				t.Fatal(preview, err)
			}
			p := preview.Paths
			if mode == "copy-shared" || mode == "overwrite-shared" || mode == "rollback" {
				p.Export = a.Path
			}
			switch mode {
			case "overwrite", "overwrite-shared":
				p.Database = ""
				_, err = s.OverwriteBackup(file, preview.Fingerprint, preview.Current.Fingerprint, p)
			case "rollback":
				// Creation and configuration can succeed. Fail only the final
				// profile publication after the incoming history was staged.
				dir := filepath.Join(filepath.Dir(scope.Database), "profile")
				p.Database = filepath.Join(t.TempDir(), "copy.db")
				if err := os.Chmod(dir, 0555); err != nil {
					t.Skip(err)
				}
				defer os.Chmod(dir, 0700)
				if f, err := os.CreateTemp(dir, "probe"); err == nil {
					f.Close()
					t.Skip("account can still create files")
				}
				if _, err := s.ImportBackup(file, preview.Fingerprint, p); err == nil || s.Settings() != other {
					t.Fatal("failed import changed the working copy", err)
				}
				if _, err := os.Stat(p.Database); !os.IsNotExist(err) {
					t.Fatal("failed import left an unconfirmed workspace")
				}
				if err := os.Chmod(dir, 0700); err != nil {
					t.Fatal(err)
				}
				// Publish the in-memory state again before restarting.
				if _, err := s.Configure(library.Setup{Mode: "save", Paths: other}); err != nil {
					t.Fatal(err)
				}
			default:
				_, err = s.ImportBackup(file, preview.Fingerprint, p)
			}
			if err != nil {
				t.Fatal(err)
			}
			s = desktop(t, filepath.Dir(scope.Database))
			if _, err := s.Resume(); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: scope.Database}}); err != nil {
				t.Fatal(err)
			}
			c := applyExport(t, s, syntheticExport(t, 3))
			if c.Previous != b.Path || s.PreviousEHExport() != b.Path || library.EHExportHistoryPending(s) != shared || (c.Warning != "") != shared {
				t.Fatal("unexpected history after restore", c)
			}
			if shared {
				if !bytes.Equal(before, readBytes(t, a.Path)) {
					t.Fatal("shared copy changed")
				}
			} else if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
				t.Fatal("local ownership was lost", err)
			}
		})
	}
}
