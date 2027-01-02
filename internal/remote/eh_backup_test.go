package remote_test

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/ulleo/ucm/internal/library"
)

func TestEHBackupDuringTransfer(t *testing.T) {
	for _, op := range []string{"export", "book"} {
		t.Run(op, func(t *testing.T) {
			opt, s, a, b := twoEHPhones(t)
			books := opt.Books
			requestEHSelection(t, a, "88")
			archive, err := books.ExportBackup(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			preview, err := books.PreviewBackup(archive)
			if err != nil || preview.Current == nil {
				t.Fatal(preview, err)
			}
			length := len(*a.db)
			if op == "export" {
				checkProgress(t, s, a.batch, "allow", "ready")
			} else {
				a.allowBooks(t, s)
				length = len(phoneZIP(t, "88"))
			}
			r, w := io.Pipe()
			defer w.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, a.url+"sync/"+op, r)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+a.token)
			req.Header.Set("X-Batch", a.batch)
			req.Header.Set("X-Gid", "88")
			req.ContentLength = int64(length)
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				if resp, _ := a.client.Do(req); resp != nil {
					resp.Body.Close()
				}
			}()
			if _, err := w.Write([]byte("partial")); err != nil {
				t.Fatal(err)
			}
			until := time.Now().Add(5 * time.Second)
			for {
				p := checkProgress(t, s, a.batch, "", "ready")
				if p.Busy && (op == "export" && p.ExportBytes >= 7 || op == "book" && p.Received >= 7) {
					break
				}
				if time.Now().After(until) {
					t.Fatal("upload never started", p)
				}
				time.Sleep(10 * time.Millisecond)
			}
			page, err := books.List(1)
			if err != nil || page.Total == 0 {
				t.Fatal("catalog no longer readable", err)
			}
			if blocked, err := books.PreviewBackup(archive); err != nil || blocked.Current != nil || blocked.Paths.Database == "" {
				t.Error("backup preview offered overwrite during transfer", err)
			}
			p := preview.Paths
			p.Database = ""
			if _, err := books.OverwriteBackup(archive, preview.Fingerprint, preview.Current.Fingerprint, p); err == nil {
				t.Fatal("stale confirmation replaced the active database")
			}
			if err := books.MoveManga(page.Items[0].GID, library.MangaMove{Category: new("合成")}); err != nil {
				t.Fatal("editing an unrelated manga was blocked", err)
			}
			checkProgress(t, s, a.batch, "stop", "stopped")
			w.Close()
			<-closed
			for checkProgress(t, s, a.batch, "", "stopped").Busy {
				if time.Now().After(until) {
					t.Fatal("upload did not stop")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if state := checkProgress(t, s, a.batch, "", "stopped"); state.Dirty {
				t.Fatal(state)
			}
			after, err := books.PreviewBackup(archive)
			if err != nil || after.Current == nil {
				t.Fatal("could not restore after cleanup", err)
			}
			if _, err := books.OverwriteBackup(archive, after.Fingerprint, after.Current.Fingerprint, p); err != nil {
				t.Fatal(err)
			}
			b.scope = b.op(t, "source", "", 200)["scope"].(string)
			leaseOp(t, b, "claim", 200)
			leaseOp(t, b, "release", 200)
		})
	}
}
