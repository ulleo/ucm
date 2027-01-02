package library_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ulleo/ucm/internal/library"
)

func TestEHReceiptMustSurviveTriggers(t *testing.T) {
	for _, trigger := range []string{
		"BEFORE INSERT ON config WHEN NEW.key LIKE 'desktop.eh_received:%' BEGIN SELECT RAISE(IGNORE); END",
		"AFTER INSERT ON config WHEN NEW.key LIKE 'desktop.eh_received:%' BEGIN UPDATE config SET value='different' WHERE key=NEW.key; END",
		"AFTER INSERT ON manga BEGIN DELETE FROM config WHERE key LIKE 'desktop.eh_received:%'; END",
	} {
		s, scope := ehSetup(t)
		seedScanRows(t, s, "CREATE TRIGGER change_receipt "+trigger)
		ehBegin(t, s, scope)
		if err := library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("83"), ehZip(t, "83/1.jpg"), t.Context().Err); err == nil {
			t.Fatal(trigger)
		}
		ehClean(t, s, scope, "83")
		if _, err := os.Stat(filepath.Join(scope.Download, "83")); !os.IsNotExist(err) {
			t.Fatal("published without receipt", err)
		}
		if page, err := s.List(1); err != nil || page.Total != 0 {
			t.Fatal("book not rolled back", page, err)
		}
		if ok, err := library.RecoverEH(s, scope, ehBatch, "83"); err != nil || ok {
			t.Fatal("receipt not rolled back", ok, err)
		}
	}
}

// Terminate the actual process while the live transaction and SQLite handles
// are open. A return or panic here would run rollback and mask the defect.
func TestEHInterruptedWorkingTransaction(t *testing.T) {
	if root := os.Getenv("UCM_TEST_CRASH_ROOT"); root != "" {
		s := desktop(t, root)
		if _, err := s.Resume(); err != nil {
			t.Fatal(err)
		}
		scope, err := library.EHSource(s)
		if err != nil {
			t.Fatal(err)
		}
		ehBegin(t, s, scope)
		calls := 0
		err = library.ReceiveEH(t.Context(), s, scope, ehBatch, ehNew("75"), ehZip(t, "75/1.jpg"), func() error {
			calls++
			if calls == 1 && os.Getenv("UCM_TEST_CHECKPOINT") == "before" || calls == 2 {
				os.Exit(73)
			}
			return nil
		})
		t.Fatal("checkpoint missed", err)
	}
	for _, mode := range []string{"before", "after", "recover", "replace", "alias", "modified", "payload", "extra"} {
		t.Run(mode, func(t *testing.T) {
			_, scope := ehSetup(t)
			original := readBytes(t, scope.Database)
			root := filepath.Dir(scope.Database)
			child := exec.Command(os.Args[0], "-test.run=^TestEHInterruptedWorkingTransaction$")
			child.Env = append(os.Environ(), "UCM_TEST_CRASH_ROOT="+root, "UCM_TEST_CHECKPOINT="+mode)
			var exit *exec.ExitError
			if log, err := child.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("child: %s %v", log, err)
			}
			path := scope.Database + "-journal"
			journal := readBytes(t, path)
			if len(journal) < 512 {
				t.Fatal("missing SQLite journal")
			}
			next := desktop(t, root)
			if mode == "recover" {
				if ok, err := library.RecoverEH(next, scope, ehBatch, "75"); err != nil || ok {
					t.Fatal(ok, err)
				}
			}
			if mode == "replace" || mode == "alias" || mode == "modified" || mode == "payload" || mode == "extra" {
				switch mode {
				case "alias":
					if err := os.Rename(path, path+".held"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(path+".held", path); err != nil {
						t.Skip(err)
					}
				case "replace":
					if err := os.Rename(path, path+".held"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, journal, 0600); err != nil {
						t.Fatal(err)
					}
				case "modified", "payload":
					if mode == "modified" {
						journal[13] ^= 1
					} else {
						journal[len(journal)-1] ^= 1
					}
					if err := os.WriteFile(path, journal, 0600); err != nil {
						t.Fatal(err)
					}
				case "extra":
					if err := os.WriteFile(scope.Database+"-shm", []byte("unrelated"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := next.Resume(); err == nil {
					t.Fatal("unexpected journal accepted")
				}
				if !bytes.Equal(journal, readBytes(t, path)) || !bytes.Equal(original, readBytes(t, scope.Database)) {
					t.Fatal("touched unverified journal or database")
				}
				return
			}
			page, err := next.Resume()
			if err != nil || page.Total != 0 {
				t.Fatal("unable to restore original working database", page, err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatal("journal unresolved", err)
			}
			if !bytes.Equal(original, readBytes(t, scope.Database)) {
				t.Fatal("uncommitted changes survived")
			}
			if ok, err := library.RecoverEH(next, scope, ehBatch, "75"); err != nil || ok {
				t.Fatal(ok, err)
			}
			preview, err := library.PreviewEH(next, scope.ID, []string{"75"})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "before" {
				if preview[0].Kind != "new" {
					t.Fatal(preview)
				}
			} else if preview[0].Kind != "register" || string(readBytes(t, filepath.Join(scope.Download, "75", "1.jpg"))) != "page" {
				t.Fatal(preview)
			}
		})
	}
}
