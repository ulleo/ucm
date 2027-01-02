package remote

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/library"
	"github.com/ulleo/ucm/internal/local"
)

func SyntheticEHExport(t *testing.T, items []library.EHItem) (*library.EHExport, []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("CREATE TABLE DOWNLOADS(GID INTEGER PRIMARY KEY, TITLE TEXT)"); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if _, err = tx.Exec("INSERT INTO DOWNLOADS(GID,TITLE) VALUES(?,?)", item.GID, item.Title); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return &library.EHExport{Name: "export.db", Bytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}, data
}

type ehUploadTail func() error

func (f ehUploadTail) Read([]byte) (int, error) { return 0, f() }

// Snapshot the actual receipt file immediately after reading the final bytes,
// before the ZIP can be validated or any library transaction can start. The
// normal receive then either aborts or commits. Reopen the snapshot against
// that library outcome to test both crash windows without killing a process.
func TestEHSyncRestartAfterReadingZIP(t *testing.T) {
	for _, commit := range []bool{false, true} {
		name := "before-commit"
		if commit {
			name = "after-commit"
		}
		t.Run(name, func(t *testing.T) {
			books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
			paths := library.Paths{Database: filepath.Join(t.TempDir(), "synthetic.db"), Download: t.TempDir()}
			if _, err := books.Configure(library.Setup{Mode: "create", Paths: paths}); err != nil {
				t.Fatal(err)
			}
			scope, err := library.EHSource(books)
			if err != nil {
				t.Fatal(err)
			}
			settings, err := library.NewViewerSettings(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			const device = "synthetic"
			s := &Service{options: Options{Books: books}, settings: settings,
				cfg: config{Enabled: true, Grants: []grant{{Device: Device{ID: device}}}}}
			e := &s.receiver
			e.init(s)
			in := ehCommand{Batch: uuid.NewString(), Scope: scope.ID,
				Items: []library.EHItem{{EHMatch: library.EHMatch{GID: "42", Kind: "new"}, Title: "合成", Files: 1, Bytes: 3}}}
			inMeta, data := SyntheticEHExport(t, in.Items)
			in.Export = inMeta
			if _, err := e.previewAccess(device, "claim", in); err != nil {
				t.Fatal(err)
			}
			if _, err := e.request(t.Context(), device, in); err != nil {
				t.Fatal(err)
			}
			if _, err := s.EHSync(in.Batch, "allow", false); err != nil {
				t.Fatal(err)
			}
			if got, err := e.receiveExport(t.Context(), &access{id: device, ctx: t.Context()}, in.Batch, inMeta.Bytes, bytes.NewReader(data)); err != nil || !got.ExportReady {
				t.Fatal(got, err)
			}
			var zipData bytes.Buffer
			z := zip.NewWriter(&zipData)
			page, err := z.Create("42/001.png")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = page.Write([]byte("abc")); err != nil {
				t.Fatal(err)
			}
			if err = z.Close(); err != nil {
				t.Fatal(err)
			}
			size := int64(zipData.Len())
			var snapshot ehLog
			capture := ehUploadTail(func() error {
				raw, err := settings.LoadEHSync(0)
				if err != nil {
					return err
				}
				if err = json.Unmarshal(raw, &snapshot); err != nil {
					return err
				}
				if !commit {
					return errors.New("合成中断")
				}
				return io.EOF
			})
			send := func(receiver *ehReceiver, data io.Reader) ehStatus {
				t.Helper()
				body := &ehUpload{reader: data, control: http.NewResponseController(httptest.NewRecorder())}
				out, err := receiver.receive(t.Context(), &access{id: device, ctx: t.Context()}, in.Batch, "42", size, body)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			first := send(e, io.MultiReader(bytes.NewReader(zipData.Bytes()), capture))
			if first.Received != size || len(first.Results) != 1 || first.Results[0].OK != commit {
				t.Fatalf("unexpected initial result: %+v", first)
			}
			e.shutdown()
			if snapshot.Pending != "42" || len(snapshot.Results) != 0 {
				t.Fatalf("expected an unresolved upload, got %+v", snapshot)
			}
			if err := settings.SaveEHSync(0, snapshot); err != nil {
				t.Fatal(err)
			}
			reopened := new(ehReceiver)
			reopened.init(s)
			defer reopened.shutdown()
			for range 2 {
				status, err := reopened.command(device, "status", ehCommand{Batch: in.Batch})
				if err != nil || status.Dirty || status.Received != size || (len(status.Results) == 1) != commit {
					t.Fatalf("reconciliation: %+v, want %d received, err=%v", status, size, err)
				}
			}
			if _, err := reopened.command(device, "resume", ehCommand{Batch: in.Batch}); err != nil {
				t.Fatal(err)
			}
			want := size
			if !commit {
				want *= 2
			}
			for range 2 {
				out := send(reopened, bytes.NewReader(zipData.Bytes()))
				if out.Received != want || len(out.Results) != 1 || !out.Results[0].OK || out.Results[0].Bytes != size {
					t.Fatalf("retry: %+v, want %d received", out, want)
				}
			}
		})
	}
}

// Advance the heartbeat boundary instead of waiting 90 seconds. The response
// can only start when a nonempty block of local data was actually read.
func TestEHSlowRegistrationKeepsOneJSONResponse(t *testing.T) {
	for _, failed := range []bool{false, true} {
		w := httptest.NewRecorder()
		ctx, cancel := context.WithCancel(t.Context())
		p := ehReadResponse{writer: guardedWriter{w, ctx}, cancel: cancel}
		p.pulse(0)
		if w.Flushed {
			t.Fatal("sent idle heartbeat")
		}
		p.pulse(32768)
		p.pulse(32768)
		if !w.Flushed || w.Body.String() != "\n" || w.Header().Get("Content-Type") != "application/json" {
			t.Fatal("expected one JSON heartbeat")
		}
		if failed {
			p.fail(409, "changed", "原件更换")
		} else {
			p.reply(200, map[string]string{"identity": "bound"})
		}
		var data map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || failed && data["code"] != "changed" || !failed && data["identity"] != "bound" {
			t.Fatal(data, err)
		}
		cancel()
	}
	ctx, revoke := context.WithCancel(t.Context())
	w := httptest.NewRecorder()
	read, stop := context.WithCancel(t.Context())
	defer stop()
	p := ehReadResponse{writer: guardedWriter{w, ctx}, cancel: stop}
	revoke()
	p.pulse(1)
	if read.Err() == nil || w.Flushed {
		t.Fatal("continued reading after revocation")
	}
}

func TestEHClaimExpiryCancelsPreparationAndFencesLateRequests(t *testing.T) {
	books := library.NewDesktop(nil, filepath.Join(t.TempDir(), "desktop.yaml"))
	t.Cleanup(func() { books.ServiceShutdown() })
	paths := library.Paths{Database: filepath.Join(t.TempDir(), "synthetic.db"), Download: t.TempDir()}
	if _, err := books.Configure(library.Setup{Mode: "create", Paths: paths}); err != nil {
		t.Fatal(err)
	}
	source, err := library.EHSource(books)
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{options: Options{Books: books}, cfg: config{Enabled: true, Grants: []grant{{Device: Device{ID: "one"}}, {Device: Device{ID: "two"}}}}}
	e := &s.receiver
	e.service = s
	one := ehCommand{Scope: source.ID, Batch: uuid.NewString()}
	two := ehCommand{Scope: source.ID, Batch: uuid.NewString()}
	for _, op := range []string{"preview", "prepare"} {
		if _, err := e.previewAccess("one", op, one); !errors.Is(err, errOccupied) {
			t.Fatalf("%s without a claim: %v", op, err)
		}
	}
	first, err := e.previewAccess("one", "claim", one)
	if err != nil {
		t.Fatal(err)
	}
	e.claim.until = time.Now().Add(time.Second)
	if renewed, err := e.previewAccess("one", "claim", one); err != nil || first != renewed || time.Until(e.claim.until) < 40*time.Second {
		t.Fatalf("renewal interrupted preparation: %v", err)
	}
	if _, err := e.previewAccess("two", "claim", two); !errors.Is(err, errOccupied) {
		t.Fatal(err)
	}
	e.claim.until = time.Now().Add(-time.Second)
	second, err := e.previewAccess("two", "claim", two)
	if err != nil || first.Err() == nil {
		t.Fatalf("expiry: %v", err)
	}
	_, _ = e.previewAccess("one", "release", one)
	if _, err = e.previewAccess("one", "prepare", one); !errors.Is(err, errOccupied) || second.Err() != nil {
		t.Fatal("late release lost exclusivity", err)
	}
	e.claim.until = time.Now().Add(-time.Second)
	e.tick()
	if second.Err() == nil || e.claim != nil {
		t.Fatal("idle preview did not expire")
	}
	if err = e.checkSlot("two", two, false); !errors.Is(err, errOccupied) {
		t.Fatal("expired preview can still submit", err)
	}
	// A batch waiting for reconciliation or a durable cleanup receipt
	// remains exclusive, even if its visible state is already terminal.
	e.log = ehLog{Batch: one.Batch, State: "stopped", Pending: "1"}
	if _, err = e.previewAccess("two", "claim", two); !errors.Is(err, errOccupied) {
		t.Fatal(err)
	}
	e.log.Pending = ""
	e.unsaved = true
	if _, err = e.previewAccess("two", "claim", two); !errors.Is(err, errOccupied) {
		t.Fatal(err)
	}
	e.unsaved = false
	restored, err := e.previewAccess("two", "claim", two)
	if err != nil {
		t.Fatal(err)
	}
	s.cfg.Grants = nil
	e.tick()
	if restored.Err() == nil {
		t.Fatal("revoked preview still held the slot")
	}
}

type ehDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *ehDeadlineRecorder) SetReadDeadline(d time.Time) error {
	w.deadlines = append(w.deadlines, d)
	return nil
}

func TestEHSelectionProgressIdleCancellationAndFailure(t *testing.T) {
	lease := &ehClaim{ctx: t.Context(), until: time.Now().Add(time.Second)}
	e := ehReceiver{claim: lease}
	w := &ehDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	u := &ehUpload{control: http.NewResponseController(w), reader: bytes.NewReader([]byte("12")), onProgress: func() { e.renewSelection(lease) }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stop := u.interruptible(ctx)
	var one [1]byte
	for i := range 2 {
		if i != 0 {
			u.deadline = time.Now().Add(time.Second)
		}
		if n, err := u.Read(one[:]); n != 1 || err != nil || len(w.deadlines) != i+1 || time.Until(w.deadlines[i]) < 25*time.Second {
			t.Fatal(n, err, w.deadlines)
		}
	}
	if time.Until(lease.until) < 40*time.Second {
		t.Fatal("未续期正在传输的清单")
	}
	lease.until = time.Now().Add(-time.Second)
	e.renewSelection(lease)
	if time.Until(lease.until) > 0 {
		t.Fatal("已过期的占用被重新激活")
	}
	u.deadline = time.Now().Add(time.Second)
	if n, err := u.Read(one[:]); n != 0 || err != io.EOF || len(w.deadlines) != 2 {
		t.Fatal(n, err, w.deadlines)
	}
	cancel()
	if _, err := u.Read(one[:]); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	stop()
	for _, input := range []struct {
		body io.Reader
		want int
	}{
		{ehUploadTail(func() error { return os.ErrDeadlineExceeded }), 408},
		{bytes.NewBufferString("{"), 408},
		{bytes.NewBufferString("???"), 400},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/sync/request", input.body)
		if e.readSelection(w, req, "one", &ehCommand{}) || w.Code != input.want {
			t.Fatal(w.Code)
		}
	}
}

func TestEHRestartRestoresStageReservationBeforeCleanup(t *testing.T) {
	for _, offline := range []bool{true, false} {
		parent := t.TempDir()
		download := filepath.Join(parent, "download")
		if err := os.Mkdir(download, 0700); err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(t.TempDir(), "desktop.yaml")
		path := library.Paths{Database: filepath.Join(t.TempDir(), "work.db"), Download: download}
		books := library.NewDesktop(nil, profile)
		if _, err := books.Configure(library.Setup{Mode: "create", Paths: path}); err != nil {
			t.Fatal(err)
		}
		scope, err := library.EHSource(books)
		if err != nil {
			t.Fatal(err)
		}
		settings, err := library.NewViewerSettings(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		batch := uuid.NewString()
		items := []library.EHItem{{EHMatch: library.EHMatch{GID: "68", Kind: "new"}, Files: 1, Bytes: 3}}
		meta, _ := SyntheticEHExport(t, items)
		plan := ehPlan{Batch: batch, Scope: scope, Items: items, Export: meta}
		log := ehLog{Batch: batch, Slot: 1, State: "paused", Pending: "68", Results: map[string]ehResult{}, PlanHash: plan.hash(), Export: library.EHExportReceipt{Scope: scope, Path: filepath.Join(t.TempDir(), "synthetic.db")}}
		if err := settings.SaveEHSync(1, plan); err != nil {
			t.Fatal(err)
		}
		if err := settings.SaveEHSync(0, log); err != nil {
			t.Fatal(err)
		}
		books.ServiceShutdown()
		next := library.NewDesktop(nil, profile)
		if _, err := next.Resume(); err != nil {
			t.Fatal(err)
		}
		off := filepath.Join(t.TempDir(), "off")
		if offline {
			if err := os.Rename(parent, off); err != nil {
				t.Fatal(err)
			}
		}
		s := &Service{options: Options{Books: next}, settings: settings}
		e := &s.receiver
		e.init(s)
		if e.loadErr != nil {
			t.Fatal(e.loadErr)
		}
		if offline {
			if err := e.cleanup(); err == nil {
				t.Fatal("离线不应核销")
			}
			if err := os.Rename(off, parent); err != nil {
				t.Fatal(err)
			}
		}
		alias := filepath.Join(t.TempDir(), "alias")
		roots := []string{parent}
		if os.Symlink(parent, alias) == nil {
			roots = append(roots, alias)
		}
		for _, root := range roots {
			if _, err := next.SaveLocalSource(local.Source{Root: root, Name: "测试"}); err == nil {
				t.Fatal("首次定时清理前允许了重叠来源")
			}
		}
		if err := e.cleanup(); err != nil {
			t.Fatal(err)
		}
		if _, err := next.SaveLocalSource(local.Source{Root: parent, Name: "测试"}); err != nil {
			t.Fatal(err)
		}
		next.ServiceShutdown()
	}
}

func TestEHRestartProtectsOnlyUnreconciledWorkspace(t *testing.T) {
	for _, step := range []string{"export", "register", "book"} {
		t.Run(step, func(t *testing.T) {
			profile := filepath.Join(t.TempDir(), "desktop.yaml")
			books := library.NewDesktop(nil, profile)
			p := library.Paths{Database: filepath.Join(t.TempDir(), "work.db"), Download: t.TempDir()}
			if _, err := books.Configure(library.Setup{Mode: "create", Paths: p}); err != nil {
				t.Fatal(err)
			}
			scope, err := library.EHSource(books)
			if err != nil {
				t.Fatal(err)
			}
			archive, err := books.ExportBackup(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			settings, err := library.NewViewerSettings(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			item := library.EHItem{EHMatch: library.EHMatch{GID: "68", Kind: "new"}, Files: 1, Bytes: 3}
			if step == "register" {
				item.Kind, item.Identity, item.Files, item.Bytes = "register", "synthetic", 0, 0
			}
			plan := ehPlan{Batch: uuid.NewString(), Scope: scope, Items: []library.EHItem{item}}
			plan.Export, _ = SyntheticEHExport(t, plan.Items)
			log := ehLog{Batch: plan.Batch, Slot: 1, State: "stopped", Results: map[string]ehResult{}, PlanHash: plan.hash()}
			if step == "export" {
				log.ExportPending = true
			} else {
				log.Pending = item.GID
				log.Export = library.EHExportReceipt{Scope: scope, Path: filepath.Join(t.TempDir(), "synthetic.db")}
			}
			if err := settings.SaveEHSync(1, plan); err != nil {
				t.Fatal(err)
			}
			if err := settings.SaveEHSync(0, log); err != nil {
				t.Fatal(err)
			}
			books.ServiceShutdown()
			next := library.NewDesktop(nil, profile)
			defer next.ServiceShutdown()
			s := &Service{options: Options{Books: next}, settings: settings}
			e := &s.receiver
			e.init(s)
			if e.loadErr != nil {
				t.Fatal(e.loadErr)
			}
			if _, err := next.Resume(); err != nil {
				t.Fatal(err)
			}
			check := func(allowed bool) {
				t.Helper()
				view, err := next.PreviewBackup(archive)
				if err != nil || (view.Current != nil) != allowed {
					t.Fatal("overwrite availability", allowed, view.Current, err)
				}
			}
			check(false)
			other := library.Paths{Database: filepath.Join(t.TempDir(), "other.db")}
			if _, err := next.Configure(library.Setup{Mode: "create", Paths: other}); err != nil {
				t.Fatal(err)
			}
			check(true)
			if _, err := next.Configure(library.Setup{Mode: "open", Paths: library.Paths{Database: p.Database}}); err != nil {
				t.Fatal(err)
			}
			check(false)
			if err := e.cleanup(); err != nil || e.dirty() {
				t.Fatal("cleanup did not release the pin", err)
			}
			check(true)
		})
	}
}
