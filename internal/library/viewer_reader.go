package library

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
)

var (
	updatedBook   = &viewerError{409, "updated", "漫画已更新，重新打开。"}
	badViewerPage = &viewerError{422, "bad_page", "页面损坏、格式不受支持或过大。"}
)

type viewerPage = pagecodec.ViewerPage

// Nil means uninspected, unlike an unreadable image (one part, zero
// dimensions). Sessions for this edition can fill in the same slot.
type viewerPageSlot struct {
	entry int
	size  atomic.Pointer[viewerPage]
}

func (slot *viewerPageSlot) inspect(z *zip.Reader) *viewerPage {
	if size := slot.size.Load(); size != nil {
		return size
	}
	size := viewerDimensions(z.File[slot.entry])
	slot.size.Store(&size)
	return &size
}

type viewerLayout struct {
	version, change string
	pages           []viewerPageSlot
	strip           bool
}

// Only cache dimensions. A new edition or change stamp always needs its
// own inspection, even when the registration and page count are identical.
func (v *Viewer) layout(ctx context.Context, scope viewerScope, z *zip.Reader, version, change string) (viewerLayout, *viewerError) {
	v.mu.Lock()
	for _, layout := range v.layouts {
		if layout.version == version && layout.change == change {
			v.mu.Unlock()
			return layout, nil
		}
	}
	v.mu.Unlock()
	layout := viewerLayout{version: version, change: change}
	for i, entry := range z.File {
		if local.ArchiveImage(entry) {
			layout.pages = append(layout.pages, viewerPageSlot{entry: i})
		}
	}
	layout.strip = autoStrip(len(layout.pages), func(i int) *viewerPage {
		if ctx.Err() != nil {
			return nil
		}
		return layout.pages[i].inspect(z)
	})
	if ctx.Err() != nil {
		return layout, retryViewer
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if scope != v.current {
		return layout, changedLibrary
	}
	keep := []viewerLayout{layout}
	pages := len(layout.pages)
	for _, old := range v.layouts {
		if len(keep) >= 64 || pages+len(old.pages) > 65536 {
			break
		}
		if old.version != layout.version {
			keep = append(keep, old)
			pages += len(old.pages)
		}
	}
	v.layouts = keep
	return layout, nil
}

type viewerSession struct {
	displayed                               bool // guarded by v.mu, never set by prefetch
	change                                  atomic.Value
	id, device, epoch, gid, pathID, version string
	pages                                   []viewerPageSlot
	expires                                 time.Time
}

// No file handles or image bytes survive a request. On each display, reopen
// within the authorized root and compare identity and the current metadata.
func viewerVersion(f *os.File, z *zip.Reader) string {
	identity, change := viewerFileID(f)
	info, err := f.Stat()
	if err != nil || identity == "" || change == "" {
		return ""
	}
	var version strings.Builder
	fmt.Fprintf(&version, "%s:%d:%d", identity, info.ModTime().UnixNano(), info.Size())
	for _, entry := range z.File {
		fmt.Fprintf(&version, "/%d:%s:%d:%d", len(entry.Name), entry.Name, entry.CRC32, entry.UncompressedSize64)
	}
	// Include the page format in the cache key even for older clients.
	// APNG now uses one animated page instead of static PNG slices.
	return "p2-" + viewerDigest([]byte(version.String()))
}

func viewerDimensions(entry *zip.File) viewerPage {
	page := viewerPage{Parts: 1}
	r, err := entry.Open()
	if err != nil {
		return page
	}
	defer r.Close()
	return pagecodec.ViewerDimensions(r)
}

func (v *Viewer) openViewer(ctx context.Context, scope viewerScope, req *viewerRequest) (any, *viewerError) {
	if req.BookID == "" || req.PathID == "" || scope.TargetID == "" {
		return nil, unavailableBook
	}
	cardID := "book:" + req.BookID
	if req.SeriesID != "" {
		cardID = "series:" + req.SeriesID
	}
	sel, problem := v.shelf(scope).selectCard(cardID, shelfRegistration)
	if problem != nil {
		return nil, problem
	}
	index := slices.IndexFunc(sel.card.Members, func(m ShelfMember) bool { return m.BookID == req.BookID })
	if index < 0 {
		return nil, goneViewer
	}
	e := sel.editions[req.BookID]
	if scope.pathID(e.book.PackedPath) != req.PathID {
		return nil, unavailableBook
	}
	f, z, problem := e.open(scope)
	if problem != nil {
		return nil, problem
	}
	defer f.Close()
	session := &viewerSession{id: rand.Text(), device: req.device, epoch: scope.Epoch, gid: req.BookID, pathID: req.PathID, version: viewerVersion(f, z)}
	if session.version == "" {
		return nil, retryViewer
	}
	_, change := viewerFileID(f)
	session.change.Store(change)
	layout, problem := v.layout(ctx, scope, z, session.version, change)
	if problem != nil {
		return nil, problem
	}
	session.pages = layout.pages
	// v1 desktops already accept operation and page on open. Only clients
	// opting in can receive nulls. A backwards chapter turn requests -1.
	target := req.Page
	if target == -1 {
		target = len(session.pages)
	}
	sizes := make([]*viewerPage, len(session.pages))
	for i := range session.pages {
		if ctx.Err() != nil {
			return nil, retryViewer
		}
		if (req.Operation != "partial" && req.Operation != "desktop") || i+1 == target {
			sizes[i] = session.pages[i].inspect(z)
		} else {
			sizes[i] = session.pages[i].size.Load()
		}
	}
	if problem := v.recheck(scope, session); problem != nil {
		return nil, problem
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.current != scope {
		return nil, changedLibrary
	}
	// A fresh detail can open a newly packed volume before the next catalog.
	book := shelfBook{ShelfMember: sel.card.Members[index], rel: e.path.rel}
	if err := v.rememberPathsLocked(scope, []shelfBook{book}); err != nil {
		return nil, retryViewer
	}
	req.reading = session
	scan, _ := v.cleanups(scope, -1)
	reply := map[string]any{"scan": scan, "session": session.id, "packageVersion": session.version, "members": sel.card.Members, "total": len(session.pages), "strip": layout.strip, "pages": sizes}
	if req.Operation == "desktop" {
		// Older servers echo arbitrary operations on /page but return only
		// the requested slice. Negotiate whole pages before displaying any.
		reply["desktopPage"] = true
	}
	return reply, nil
}

// Register an open only after the response passes the final checks. A
// rejected open must not evict a live session or retire a client-supplied ID.
func (v *Viewer) finishReading(scope viewerScope, req viewerRequest, opening bool, verified uint64) *viewerError {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.current != scope {
		return changedLibrary
	}
	if v.replacements.Load() != verified {
		return retryViewer
	}
	session := req.reading
	if !opening {
		if v.sessions[session.id] != session || time.Now().After(session.expires) {
			return expiredViewer
		}
		session.expires = time.Now().Add(5 * time.Minute)
		if !req.Prefetch {
			session.displayed = true
		}
		return nil
	}
	if v.sessions == nil {
		v.sessions = make(map[string]*viewerSession)
	}
	var oldest *viewerSession
	for id, s := range v.sessions {
		if time.Now().After(s.expires) {
			delete(v.sessions, id)
			continue
		}
		if oldest == nil || s.expires.Before(oldest.expires) {
			oldest = s
		}
	}
	if len(v.sessions) >= 32 {
		delete(v.sessions, oldest.id)
	}
	session.expires = time.Now().Add(5 * time.Minute)
	v.sessions[session.id] = session
	return nil
}

func (v *Viewer) activeSession(req *viewerRequest, close bool) *viewerSession {
	v.mu.Lock()
	defer v.mu.Unlock()
	session := v.sessions[req.Session]
	if session == nil || session.device != req.device || session.epoch != req.Epoch {
		return nil
	}
	if time.Now().After(session.expires) {
		delete(v.sessions, req.Session)
		return nil
	}
	if close {
		delete(v.sessions, req.Session)
	} else {
		session.expires = time.Now().Add(5 * time.Minute)
	}
	return session
}

func (v *Viewer) currentArchive(scope viewerScope, s *viewerSession) (*os.File, *zip.Reader, *viewerError) {
	edition, err := readSnapshot(v.books, func(db sqliteReader) (viewerEdition, error) {
		edition, err := loadEdition(db, scope, s.gid, s.pathID)
		if err != nil || edition.path.rel == "" {
			return edition, err
		}
		// Recheck portable path reservations even if the conflict was added
		// after opening and the file itself is unchanged.
		rows, err := db.Query("SELECT packed_path FROM manga WHERE packed_path<>'' AND gid<>?", s.gid)
		if err != nil {
			return viewerEdition{}, err
		}
		defer rows.Close()
		key := targetKey(edition.path.rel)
		for rows.Next() {
			var rel string
			if err := rows.Scan(&rel); err != nil {
				return viewerEdition{}, err
			}
			if targetKey(rel) == key {
				return viewerEdition{}, nil
			}
		}
		return edition, rows.Err()
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, unavailableBook
	}
	if err != nil {
		return nil, nil, retryViewer
	}
	f, z, problem := edition.open(scope)
	if problem != nil {
		return nil, nil, problem
	}
	if viewerVersion(f, z) != s.version {
		f.Close()
		return nil, nil, updatedBook
	}
	// A failed publication may rename and relink the very same file.
	// Trust that edition again only after a bounded full re-verification.
	_, change := viewerFileID(f)
	if s.change.Load() != change {
		if !v.verifyRestored(s.gid, f, z, change) {
			f.Close()
			return nil, nil, updatedBook
		}
		s.change.Store(change)
	}
	return f, z, nil
}

func (v *Viewer) verifyRestored(gid string, f *os.File, z *zip.Reader, change string) bool {
	budget := uint64(1 << 30)
	for _, entry := range z.File {
		size := entry.UncompressedSize64
		if size > uint64(pagecodec.MaxBytes) || size > budget {
			return false
		}
		budget -= size
	}
	expected, err := readSnapshot(v.books, func(db sqliteReader) (string, error) { return archivePayload(db, gid) })
	if err != nil || expected == "" {
		return false
	}
	actual, err := cbz.PayloadFingerprint(z)
	_, after := viewerFileID(f)
	return err == nil && after == change && actual == expected
}

func (v *Viewer) recheck(scope viewerScope, s *viewerSession) *viewerError {
	f, _, problem := v.currentArchive(scope, s)
	if f != nil {
		f.Close()
	}
	return problem
}

func (v *Viewer) useViewer(scope viewerScope, req *viewerRequest, route string) (any, *viewerError) {
	closing := route == "/v1/close"
	s := v.activeSession(req, closing)
	if s == nil {
		return nil, expiredViewer
	}
	if closing {
		return struct{}{}, nil
	}
	req.reading = s
	if req.PackageVersion != s.version {
		return nil, updatedBook
	}
	if req.Operation == "" || len(req.Operation) > 128 || strings.ContainsAny(req.Operation, "\x00\r\n") || req.Page < 1 || req.Page > len(s.pages) || req.Part < 0 {
		return nil, invalidRequest
	}
	f, z, problem := v.currentArchive(scope, s)
	if problem != nil {
		return nil, problem
	}
	defer f.Close()
	slot := &s.pages[req.Page-1]
	cached := slot.size.Load() != nil
	size := slot.inspect(z)
	if req.Part >= size.Parts {
		return nil, invalidRequest
	}
	if route == "/v1/check" {
		// The first inspection performs I/O. Recheck the same package after
		// reading the header, just as we do after reading a page.
		if !cached {
			if problem := v.recheck(scope, s); problem != nil {
				return nil, problem
			}
		}
		return map[string]any{"page": req.Page, "part": req.Part, "operation": req.Operation, "packageVersion": s.version, "size": size}, nil
	}
	data, err := local.ArchivePages(z).Read(req.Page-1, int64(pagecodec.MaxBytes))
	if err != nil {
		return nil, badViewerPage
	}
	var img *pagecodec.Display
	if req.Operation == "desktop" || req.Operation == "desktop-still" {
		if req.Part != 0 {
			return nil, invalidRequest
		}
		// The desktop canvas lays out a whole page and plays APNG directly.
		img = pagecodec.Preview(data, pagecodec.ReaderSide, 92, req.Operation == "desktop")
	} else {
		img = size.Part(data, req.Part)
	}
	if img == nil {
		return nil, badViewerPage
	}
	if problem := v.recheck(scope, s); problem != nil {
		return nil, problem
	}
	mime := img.Type
	if img.FirstFrame {
		// Viewer stores the complete content type alongside cached bytes.
		mime += "; ucm-first-frame=1"
	}
	return viewerImage{mime: mime, version: s.version, imageID: viewerDigest(data), data: img.Data}, nil
}
