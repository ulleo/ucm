package library

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/safepath"
	"golang.org/x/text/unicode/norm"
)

const (
	ehMaxBytes int64 = 8 << 30
	ehMaxFiles       = 50000
	ehZIP            = "received.zip"
	ehOwner          = "owner.jsonl"
)

var errEHOwner = errors.New("电脑暂存位置或文件归属无法确认，已保留待检查。")
var ehReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³]|conin\$|conout\$)$`)

func ehFilename(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	return name != "" && len(name) <= 255 && utf8.ValidString(name) && !strings.HasPrefix(name, ".") &&
		!strings.ContainsAny(name, "/\\<>:\"|?*") && strings.IndexFunc(name, unicode.IsControl) == -1 &&
		strings.TrimRight(name, " .") == name && !ehReserved.MatchString(strings.TrimRight(base, " "))
}

// Validate names and the complete size/count manifest before creating any
// extracted files. The ZIP's numeric prefix is never used as a path.
func ehEntries(z *zip.Reader, item EHItem) error {
	if len(z.File) != item.Files {
		return errors.New("接收包文件数与清单不符。")
	}
	seen := map[string]bool{}
	var total int64
	var pages ehPageNumbers
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, item.GID+"/")
		key := safepath.Key(name)
		if !ok || !ehFilename(name) || seen[key] || !f.Mode().IsRegular() || f.Flags&1 != 0 {
			return errors.New("接收包中有异常、重名或不属于本 GID 的文件。")
		}
		seen[key] = true
		if f.UncompressedSize64 > uint64(ehMaxBytes-total) {
			return errors.New("单本原件超过 8 GiB。")
		}
		total += int64(f.UncompressedSize64)
		if cbz.ImageName(name) {
			if f.UncompressedSize64 == 0 {
				return errors.New("接收包中有空图片。")
			}
			pages.add(name)
		}
	}
	if pages.gap() {
		return errors.New("接收包中的图片页码有缺失或重复。")
	}
	if pages.count == 0 || item.Bytes >= 0 && total != item.Bytes {
		return errors.New("接收包缺少图片或原件大小与清单不符。")
	}
	return nil
}

type ehStage struct {
	parent, dir        *os.Root
	name, journal, key string
	active             func() bool
	// The pre-publication check also rejects edits made in place after
	// extraction. Cleanup needs only the durable ownership journal.
	files map[string]os.FileInfo
}

// The desktop can change source settings during an upload. Publish these
// paths under the same writer lock used by source admission, before the
// first file is created. Keep them reserved between receive and cleanup,
// including failed cleanups. Holding the writer across network I/O would
// block unrelated editing.
type ehReservation struct {
	key   string
	paths []string
}

func (stage *ehStage) close() {
	if stage.dir != nil {
		stage.dir.Close()
	}
	stage.parent.Close()
}

func (stage *ehStage) path() string { return filepath.Join(stage.parent.Name(), stage.name) }

func (stage *ehStage) intact() bool {
	return sameDirectory(stage.parent, stage.parent.Name()) && sameDirectory(stage.dir, stage.path())
}

func ehStageReservation(scope EHScope, batch, gid string) (*ehReservation, error) {
	if scope.StageKey == "" || scope.ID == "" || batch == "" || !ehGID.MatchString(gid) || scope.ParentID == "" || !filepath.IsAbs(scope.Physical) || filepath.Clean(scope.Physical) != scope.Physical {
		return nil, errEHOwner
	}
	parent := filepath.Dir(scope.Physical)
	key := ehDigest(scope.StageKey, scope.ID, batch, gid)
	suffix := ehDigest(key)[:32]
	return &ehReservation{key: key, paths: []string{filepath.Join(parent, ".ucm-eh-"+suffix), filepath.Join(parent, ".ucm-owner-"+suffix+".jsonl")}}, nil
}

// Restore the admission fence from the saved plan even if the volume has
// not mounted. Cleanup will independently verify the disk and ownership.
func ReserveEHStage(s *Service, scope EHScope, batch, gid string) error {
	reserve, err := ehStageReservation(scope, batch, gid)
	if err != nil {
		return err
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	if held := s.ehReserved.Load(); held != nil && held.key != reserve.key {
		return errEHOwner
	}
	s.ehReserved.Store(reserve)
	return nil
}

// Only the admission check takes the writer. ZIP reception and extraction
// retain pinned roots instead, and do not block the desktop or reader.
func ehOpenStage(ctx context.Context, s *Service, scope EHScope, batch, gid string, create bool) (*ehStage, error) {
	reserve, err := ehStageReservation(scope, batch, gid)
	if err != nil {
		return nil, err
	}
	parent := filepath.Dir(scope.Physical)
	if path, id := viewerLocation(parent, true, nil); path != parent || id != scope.ParentID {
		return nil, errEHOwner
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	stage := &ehStage{parent: root, key: reserve.key, name: filepath.Base(reserve.paths[0]), journal: filepath.Base(reserve.paths[1])}
	ok := false
	defer func() {
		if !ok {
			stage.close()
		}
	}()
	if !sameDirectory(root, parent) {
		return nil, errEHOwner
	}
	missing := false
	if !create {
		info, err := root.Lstat(stage.name)
		if os.IsNotExist(err) {
			missing = true
			if _, err := root.Lstat(stage.journal); os.IsNotExist(err) {
				return nil, nil
			}
		} else if err != nil || !info.IsDir() {
			return nil, errEHOwner
		}
	}
	if err := reserveEHWriter(ctx, s); err != nil {
		return nil, err
	}
	defer s.writer.Unlock()
	if create && !s.ehActive(scope, batch) {
		return nil, ErrEHScope
	}
	if create {
		lease := s.ehBatch.Load()
		stage.active = func() bool { return lease != nil && *lease == batch && s.ehBatch.Load() == lease }
	}
	paths := reserve.paths
	if _, err := s.snapshot(s.current).check(paths...); err != nil {
		return nil, errEHOwner
	}
	// A startup retry can run before the service opens a workspace.
	outputs := []string{s.settingsFile, s.viewerDir, s.webPBackup, scope.Physical, scope.Database}
	if s.current.Database != "" {
		outputs = append(outputs, s.profileOutputs(s.current)...)
	}
	if err := isolate(paths, outputs...); err != nil {
		return nil, errEHOwner
	}
	if held := s.ehReserved.Load(); held != nil && held.key != reserve.key {
		return nil, errEHOwner
	}
	if create {
		if !ehRoom(parent, 4096) {
			return nil, ErrEHSpace
		}
		if _, err := root.Lstat(stage.journal); !os.IsNotExist(err) {
			return nil, errEHOwner
		}
		if err := root.Mkdir(stage.name, 0700); err != nil {
			return nil, err
		}
	}
	s.ehReserved.Store(reserve)
	if !missing {
		stage.dir, err = root.OpenRoot(stage.name)
		if err != nil || !stage.intact() {
			return nil, errEHOwner
		}
	}
	ok = true
	return stage, nil
}

type ehOwned struct {
	Name, Proof string
}

func (stage *ehStage) proof(name string, f *os.File) string {
	id, _ := viewerFileID(f)
	if id == "" {
		return ""
	}
	return ehDigest(stage.key, name, id)
}

// Record the file ID before writing any bytes, including for the partial ZIP.
// Never remove an item merely because its filename looks like ours.
func (stage *ehStage) record(log *os.File, name string, f *os.File) error {
	// HFS+ can return a decomposed spelling of a name written as NFC.
	name = norm.NFC.String(name)
	proof := stage.proof(name, f)
	if proof == "" {
		return errEHOwner
	}
	return json.NewEncoder(log).Encode(ehOwned{name, proof})
}

type ehReader struct {
	ctx    context.Context
	r      io.Reader
	active func() bool
}

func (r ehReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if !r.active() {
		return 0, ErrEHScope
	}
	return r.r.Read(p)
}

func (stage *ehStage) receive(ctx context.Context, item EHItem, body io.Reader) error {
	log, err := stage.parent.OpenFile(stage.journal, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	if err = stage.record(log, ehOwner, log); err != nil {
		return err
	}
	dir, err := stage.dir.Open(".")
	if err != nil {
		return err
	}
	err = stage.record(log, ".", dir)
	dir.Close()
	if err != nil {
		return err
	}
	f, err := stage.dir.OpenFile(ehZIP, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = stage.record(log, ehZIP, f); err != nil {
		return err
	}
	size, err := io.Copy(f, io.LimitReader(ehReader{ctx, body, stage.active}, ehMaxBytes+1))
	if err != nil {
		return err
	}
	if size > ehMaxBytes {
		return errors.New("单本 ZIP 超过 8 GiB。")
	}
	z, err := zip.NewReader(f, size)
	if err != nil {
		return errors.New("无法读取接收包。")
	}
	if err = ehEntries(z, item); err != nil {
		return err
	}
	var required uint64
	for _, entry := range z.File {
		required += entry.UncompressedSize64 + uint64(len(entry.Name)+128)
	}
	if !ehRoom(stage.path(), required) {
		return ErrEHSpace
	}
	if !stage.intact() {
		return errEHOwner
	}
	if err = stage.dir.Mkdir("book", 0700); err != nil {
		return err
	}
	book, err := stage.dir.OpenRoot("book")
	if err != nil {
		return err
	}
	defer book.Close()
	handle, err := book.Open(".")
	if err != nil {
		return err
	}
	err = stage.record(log, "book", handle)
	handle.Close()
	if err != nil {
		return err
	}
	stage.files = make(map[string]os.FileInfo, len(z.File))
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimPrefix(entry.Name, item.GID+"/")
		out, err := book.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		err = stage.record(log, "book/"+name, out)
		if err == nil {
			err = cbz.ReadVerifiedEntry(entry, func(r io.Reader) error {
				_, err := io.Copy(out, ehProgressReader{ehInspection{ctx: ctx, active: stage.active}, r})
				return err
			})
		}
		if err == nil {
			err = stageFileData(out)
		}
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		// Windows can defer updating LastWriteTime until close. The
		// journal separately retains the ID of the original open handle.
		if err == nil {
			stage.files[norm.NFC.String(name)], err = book.Stat(name)
		}
		if err != nil {
			return err
		}
	}
	return log.Sync()
}

func ehOpenOwned(dir *os.Root, name string, directory bool) (*os.File, error) {
	before, err := dir.Lstat(name)
	if err != nil || before.IsDir() != directory || !directory && (!before.Mode().IsRegular() || !singleLink(filepath.Join(dir.Name(), name), before)) {
		return nil, errEHOwner
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, errEHOwner
	}
	return f, nil
}

func (stage *ehStage) owners() (map[string]string, error) {
	f, err := ehOpenOwned(stage.parent, stage.journal, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	decoder := json.NewDecoder(io.LimitReader(f, 128<<20))
	owners := map[string]string{}
	for {
		var rec ehOwned
		if err := decoder.Decode(&rec); err == io.EOF {
			break
		} else if err != nil || rec.Proof == "" || owners[rec.Name] != "" || len(owners) >= ehMaxFiles+4 {
			return nil, errEHOwner
		}
		owners[rec.Name] = rec.Proof
	}
	if owners[ehOwner] == "" || owners[ehOwner] != stage.proof(ehOwner, f) {
		return nil, errEHOwner
	}
	if stage.dir != nil {
		dir, err := stage.dir.Open(".")
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		if owners["."] == "" || owners["."] != stage.proof(".", dir) {
			return nil, errEHOwner
		}
	}
	return owners, nil
}

func ehNames(dir *os.Root) ([]string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

// Revalidate the exact directory and each file. A partial cleanup can leave
// entries absent, but an unexpected file, link or replacement always stops us.
func (stage *ehStage) verify(owners map[string]string, dir *os.Root, name string) error {
	key := norm.NFC.String(name)
	if dir != stage.dir {
		key = "book/" + key
	}
	if owners[key] == "" {
		return errEHOwner
	}
	f, err := ehOpenOwned(dir, name, key == "book")
	if err != nil {
		return err
	}
	defer f.Close()
	if stage.proof(key, f) != owners[key] {
		return errEHOwner
	}
	if stage.files != nil && dir != stage.dir {
		info, err := f.Stat()
		if err != nil || !sameVersion(stage.files[norm.NFC.String(name)], info) {
			return errEHOwner
		}
	}
	return nil
}

func (stage *ehStage) checkBook(ctx context.Context, owners map[string]string, expected int, cleanup bool) error {
	if err := stage.verify(owners, stage.dir, "book"); err != nil {
		return err
	}
	book, err := stage.dir.OpenRoot("book")
	if err != nil {
		return err
	}
	defer book.Close()
	if !sameDirectory(book, filepath.Join(stage.path(), "book")) {
		return errEHOwner
	}
	names, err := ehNames(book)
	if err != nil {
		return err
	}
	if !cleanup && len(names) != expected {
		return errEHOwner
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stage.verify(owners, book, name); err != nil {
			return err
		}
		if cleanup {
			if !stage.intact() {
				return errEHOwner
			}
			if err := book.Remove(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// CleanupEH needs the saved batch scope, not a mounted database or a live
// phone. The caller has already stopped this attempt and closed its reader.
func CleanupEH(s *Service, scope EHScope, batch, gid string) (result error) {
	defer func() {
		if held := s.ehReserved.Load(); result == nil && held != nil && held.key == ehDigest(scope.StageKey, scope.ID, batch, gid) {
			s.ehReserved.CompareAndSwap(held, nil)
		}
	}()
	stage, err := ehOpenStage(context.Background(), s, scope, batch, gid, false)
	if err != nil || stage == nil {
		return err
	}
	defer stage.close()
	// The durable ownership journal is a sibling. Leave it in place even
	// while removing the empty directory so an interrupted removal or sharing
	// violation can be retried without trusting a bare directory name.
	owners, err := stage.owners()
	if err != nil {
		return err
	}
	if stage.dir != nil {
		if err := stage.removeFiles(owners); err != nil {
			return err
		}
	}
	f, err := ehOpenOwned(stage.parent, stage.journal, false)
	if err != nil {
		return err
	}
	proof := stage.proof(ehOwner, f)
	f.Close()
	if proof != owners[ehOwner] || !sameDirectory(stage.parent, stage.parent.Name()) {
		return errEHOwner
	}
	return stage.parent.Remove(stage.journal)
}

func (stage *ehStage) removeFiles(owners map[string]string) error {
	names, err := ehNames(stage.dir)
	if err != nil {
		return err
	}
	for _, name := range names {
		if name != "book" && name != ehZIP {
			return errEHOwner
		}
		if err := stage.verify(owners, stage.dir, name); err != nil {
			return err
		}
	}
	for _, name := range []string{"book", ehZIP} {
		if _, err := stage.dir.Lstat(name); os.IsNotExist(err) {
			continue
		}
		if name == "book" {
			if err := stage.checkBook(context.Background(), owners, 0, true); err != nil {
				return err
			}
		}
		if !stage.intact() {
			return errEHOwner
		}
		if err := stage.verify(owners, stage.dir, name); err != nil {
			return err
		}
		if err := stage.dir.Remove(name); err != nil {
			return err
		}
	}
	if !stage.intact() {
		return errEHOwner
	}
	info, err := stage.dir.Stat(".")
	if err != nil {
		return err
	}
	stage.dir.Close()
	stage.dir = nil
	if current, err := stage.parent.Lstat(stage.name); err != nil || !current.IsDir() || !os.SameFile(info, current) {
		return errEHOwner
	}
	return stage.parent.Remove(stage.name)
}
