package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
)

// EHScope stays on this computer. Only the opaque ID is sent to the phone.
// StageKey belongs to a particular saved batch, not to a directory on disk.
type EHScope struct {
	ID, Database, Download                               string
	Empty                                                bool
	Physical, DatabaseID, DownloadID, ParentID, StageKey string
}

type EHMatch struct {
	GID      string `json:"gid"`
	Kind     string `json:"kind"`
	Reason   string `json:"reason,omitempty"`
	Identity string `json:"identity,omitempty"`
	Pages    int    `json:"pages,omitempty"`
}

type EHItem struct {
	EHMatch
	Title    string   `json:"title"`
	TitleJpn string   `json:"titleJpn,omitempty"`
	Language string   `json:"language,omitempty"`
	Token    string   `json:"token,omitempty"`
	Category int      `json:"category,omitempty"`
	Tags     []TagKey `json:"tags,omitempty"`
	Bytes    int64    `json:"bytes"`
	Files    int      `json:"files"`
}

var ErrEHScope = errors.New("工作库或 EhViewer 来源已更换，请重新检查并请求接收。")
var ErrEHUnavailable = errors.New("电脑暂时无法核实原工作库或下载目录，请恢复磁盘后继续同步")
var ehGID = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

func ehDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Caller holds mu. File IDs keep a replacement at the same spelling from
// inheriting an approval. A target library or desktop export is not required.
func (s *Service) ehScope() (EHScope, error) {
	return s.ehScopeFor(s.current)
}

func (s *Service) ehScopeFor(p Paths) (EHScope, error) {
	if s.identity == nil || s.stopping || p.Download == "" {
		return EHScope{}, errors.New("请先在电脑的「漫画来源 → 设置 EhViewer」中设置下载目录。")
	}
	db, dbID := viewerLocation(p.Database, false, s.identity)
	root, id := viewerLocation(p.Download, true, nil)
	parent, parentID := viewerLocation(filepath.Dir(root), true, nil)
	if dbID == "" || id == "" || parentID == "" || root == parent || readableScanRoot(root) == nil || !ehCanReceive(root, parent) {
		return EHScope{}, errors.New("请检查电脑 EhViewer 下载目录和上级目录的读写权限及可用性。")
	}
	return EHScope{Database: p.Database, Download: p.Download, Physical: root,
		DatabaseID: dbID, DownloadID: id, ParentID: parentID,
		ID: ehDigest(db, dbID, p.Download, root, id, parentID, p.Export, s.ehEpoch)}, nil
}

func EHSource(s *Service) (EHScope, error) {
	return readSnapshot(s, func(db sqliteReader) (EHScope, error) {
		scope, err := s.ehScope()
		if err != nil {
			return EHScope{}, err
		}
		if err = s.ehAvailable(db, scope); err != nil {
			return EHScope{}, err
		}
		scope.StageKey = rand.Text()
		err = db.QueryRow("SELECT NOT EXISTS(SELECT 1 FROM manga)").Scan(&scope.Empty)
		return scope, err
	})
}

// An absent drive, a failed read or a delayed workspace open does not prove
// a change of identity. Only a positive mismatch invalidates an approval.
func VerifyEHSource(s *Service, expected EHScope) error {
	now, err := EHSource(s)
	if err == nil {
		if now.ID != expected.ID {
			return ErrEHScope
		}
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.path != "" && (s.identity == nil || s.current.Database != expected.Database || s.current.Download != expected.Download) {
		return ErrEHScope
	}
	if _, id := viewerLocation(expected.Database, false, nil); id != "" && id != expected.DatabaseID {
		return ErrEHScope
	}
	if _, id := viewerLocation(expected.Download, true, nil); id != "" && id != expected.DownloadID {
		return ErrEHScope
	}
	return ErrEHUnavailable
}

// The Viewer holds the published immutable source history, including roots
// from libraries no longer open. The writer checks its latest full snapshot
// again at batch admission and before each commit.
func (s *Service) ehAvailable(db sqliteReader, scope EHScope) error {
	if err := ehSeparate(db, s.current, scope); err != nil {
		return err
	}
	if v := s.viewer.Load(); v != nil {
		if protected := v.protected.Load(); protected != nil {
			return ehCheckHistory(*protected, scope)
		}
	}
	return nil
}

// The only exception to read-only sources is an append to this exact
// download root. In particular it never authorizes a local source nested in
// that tree, or a download root inside some other collection.
func ehSeparate(db sqliteReader, p Paths, scope EHScope) error {
	roots, err := readLocalSources(db)
	if err != nil {
		return err
	}
	other := []string{p.Export, p.Database, p.Kavita}
	for _, source := range roots {
		other = append(other, source.Root)
	}
	if err := isolate([]string{scope.Physical}, other...); err != nil {
		return errors.New("EhViewer 下载目录与其他来源或工作库、书库重叠，不能接收。")
	}
	return nil
}

// BeginEH and task admission use the same writer lock. While data is being
// transferred the lock stays available for foreground edits and reads.
func BeginEH(s *Service, scopeID, batch string) error {
	if err := s.lockWrite(); err != nil {
		return err
	}
	defer s.unlockWrite()
	if active := s.ehBatch.Load(); active != nil && *active != batch {
		return errors.New("另有手机同步正在进行。")
	}
	scope, err := s.ehScope()
	if err != nil {
		return ErrEHUnavailable
	}
	if scope.ID != scopeID || batch == "" {
		return ErrEHScope
	}
	if err := ehCheckHistory(s.snapshot(s.current), scope); err != nil {
		return err
	}
	s.ehBatch.Store(&batch)
	return nil
}

func EndEH(s *Service, batch string) {
	if active := s.ehBatch.Load(); active != nil && *active == batch {
		s.ehBatch.CompareAndSwap(active, nil)
	}
}

// The phone starts with the inexpensive manifest, then binds contents only
// for selected registrations. Internal single-step callers need the full key.
func PreviewEHCandidates(ctx context.Context, s *Service, scopeID string, gids []string) ([]EHMatch, error) {
	return ehInspection{ctx: ctx, before: time.Now().Unix()}.preview(s, scopeID, gids)
}

func PreviewEH(s *Service, scopeID string, gids []string) ([]EHMatch, error) {
	return ehInspection{ctx: context.Background(), before: time.Now().Unix(), contents: true}.preview(s, scopeID, gids)
}

type ehInspection struct {
	ctx      context.Context
	before   int64
	contents bool
	active   func() bool
}

func (v ehInspection) err() error {
	if v.active != nil && !v.active() {
		return ErrEHScope
	}
	return v.ctx.Err()
}

func (v ehInspection) preview(s *Service, scopeID string, gids []string) ([]EHMatch, error) {
	if err := v.err(); err != nil {
		return nil, err
	}
	type inventory struct {
		scope EHScope
		books map[string]ehRecord
	}
	// Release the snapshot before inspecting registered files or galleries.
	inv, err := readSnapshot(s, func(db sqliteReader) (inventory, error) {
		scope, err := s.ehScope()
		if err != nil || scope.ID != scopeID {
			return inventory{}, ErrEHScope
		}
		if err = s.ehAvailable(db, scope); err != nil {
			return inventory{}, err
		}
		books, err := ehRecords(db, gids)
		return inventory{scope, books}, err
	})
	if err != nil {
		return nil, err
	}
	dirs, err := ehDirectories(inv.scope.Physical)
	if err != nil {
		return nil, err
	}
	results := make([]EHMatch, 0, len(gids))
	seen := make(map[string]bool, len(gids))
	for _, gid := range gids {
		if err := v.err(); err != nil {
			return nil, err
		}
		if !ehGID.MatchString(gid) {
			return nil, errors.New("下载记录包含无效 GID。")
		}
		if seen[gid] {
			continue
		}
		seen[gid] = true
		results = append(results, v.classify(gid, inv.books[gid], dirs[gid]))
	}
	if err := v.err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if now, err := s.ehScope(); err != nil || now.ID != scopeID {
		return nil, ErrEHScope
	}
	return results, nil
}

type ehRecord struct {
	gid, source, archive, status, root string
	issue                              bool
}

func ehRecords(db sqliteReader, gids []string) (map[string]ehRecord, error) {
	data, err := json.Marshal(gids)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT gid,source_path,coalesce(packed_path,''),status,`+rootQuery+`,
		EXISTS(SELECT 1 FROM config WHERE key IN (?3||gid,?4||gid,?5||gid,?6||gid))
		FROM manga WHERE gid IN (SELECT 'ehv:'||value FROM json_each(?2))`, initialArchiveRoot, string(data),
		issuePrefix+issueScan+":", issuePrefix+issueWebP+":", issuePrefix+issueArchive+":", issuePrefix+issueTarget+":")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := map[string]ehRecord{}
	for rows.Next() {
		var r ehRecord
		if err := rows.Scan(&r.gid, &r.source, &r.archive, &r.status, &r.root, &r.issue); err != nil {
			return nil, err
		}
		records[strings.TrimPrefix(r.gid, "ehv:")] = r
	}
	return records, rows.Err()
}

// EHDirectoryWarning counts direct GID directories only. No import, source
// registration, reconciliation or inspection of the individual books.
func EHDirectoryWarning(scope EHScope, records int) string {
	entries, err := os.ReadDir(scope.Physical)
	if err != nil {
		return ""
	}
	ids := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if gid, _ := ehDirectoryGID(entry.Name()); entry.IsDir() && gid != "" {
			ids[gid] = true
		}
	}
	if len(ids) >= records {
		return ""
	}
	return fmt.Sprintf("EhViewer 导出库有 %d 条下载记录，下载目录中可识别 %d 本漫画。仅有导出记录的作品不会自动建档。", records, len(ids))
}

type ehDirectory struct{ path, problem string }

func ehDirectoryGID(name string) (gid string, padded bool) {
	digits, _, _ := strings.Cut(name, "-")
	gid = strings.TrimLeft(digits, "0")
	if !ehGID.MatchString(gid) {
		return "", false
	}
	return gid, digits != gid
}

func ehDirectories(root string) (map[string]ehDirectory, error) {
	entries, err := safepath.ReadEntries(root)
	if err != nil {
		return nil, err
	}
	dirs := make(map[string]ehDirectory, len(entries))
	for _, entry := range entries {
		gid, padded := ehDirectoryGID(entry.Name())
		if gid == "" {
			continue
		}
		d := ehDirectory{path: filepath.Join(root, entry.Name())}
		if _, exists := dirs[gid]; exists {
			d.problem = "电脑有多个同 GID 目录或同名文件。"
		} else if padded {
			d.problem = "电脑目录中的 GID 含前导零，无法确认归属。"
		} else if !entry.IsDir() {
			d.problem = "电脑同 GID 路径是链接或不是普通目录。"
		}
		dirs[gid] = d
	}
	return dirs, nil
}

func (v ehInspection) classify(gid string, book ehRecord, d ehDirectory) EHMatch {
	m := EHMatch{GID: gid, Kind: "skip"}
	if d.problem != "" {
		m.Reason = d.problem
		return m
	}
	if book.issue || book.status == "error" {
		m.Reason = "电脑工作库已记录原件或 CBZ 的异常，请先检查。"
		return m
	}
	// Check known page gaps before the CBZ and existing-record shortcuts.
	// Only new registrations require individual file stats.
	if d.path != "" {
		if book.gid != "" {
			v.before = 0
		}
		m.Identity, m.Pages, m.Reason = v.inspect(d.path)
		if m.Reason != "" {
			return m
		}
	}
	switch {
	case book.archive != "" || book.status == "packed":
		if ehHasArchive(book) {
			m.Kind = "packed"
		} else {
			m.Reason = "已登记的 CBZ 缺失或无法核实。"
		}
	case d.path != "" && book.gid != "":
		m.Kind = "existing"
	case d.path != "":
		m.Kind = "register"
	case book.gid == "":
		m.Kind = "new"
	case book.status != "pending" && book.status != "organized":
		m.Reason = "当前整理状态不支持补回原件。"
	case book.source != "" && !ehMissing(book.source):
		m.Reason = "登记的原件仍在其他位置或无法确认已缺失。"
	default:
		m.Kind = "restore"
		m.Identity = ehDigest(book.gid, book.source)
	}
	return m
}

func ehMissing(path string) bool {
	if !filepath.IsAbs(path) || readableScanRoot(filepath.Dir(path)) == nil {
		return false
	}
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

// Only inspect the registered path. No target traversal, metadata comparison
// or image decoding is needed to skip a stale-but-still-present registration.
func ehHasArchive(book ehRecord) bool {
	rel, err := filepath.Localize(strings.ReplaceAll(book.archive, "\\", "/"))
	if err != nil || !strings.EqualFold(filepath.Ext(rel), ".cbz") || strings.Contains(rel, ":") || !filepath.IsAbs(book.root) {
		return false
	}
	full := filepath.Join(book.root, rel)
	if actual, err := safepath.ResolveExisting(full); err != nil || actual != full {
		return false
	}
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || !singleLink(full, info) {
		return false
	}
	f, err := os.Open(full)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	return err == nil && os.SameFile(info, actual)
}

// A numeric sequence can be zero- or one-based. When pages use arbitrary
// names there is no sequence to infer from the filenames alone.
type ehPageNumbers struct {
	seen  map[int]bool
	count int
	max   int
	mixed bool
}

func (p *ehPageNumbers) add(name string) {
	p.count++
	// Match the phone's signed 32-bit page parser. A larger numeric stem
	// can be a timestamp or an opaque file name.
	n, err := strconv.ParseInt(strings.TrimSuffix(name, filepath.Ext(name)), 10, 32)
	if err != nil {
		p.mixed = true
		return
	}
	number := int(n)
	if number < 0 {
		return
	}
	if p.seen == nil {
		p.seen = map[int]bool{}
	}
	p.seen[number] = true
	p.max = max(p.max, number)
}

func (p ehPageNumbers) gap() bool {
	if p.mixed || p.count == 0 {
		return false
	}
	last := p.count
	if p.seen[0] {
		last--
	}
	return p.max != last || len(p.seen) != p.count
}

func (v ehInspection) inspect(path string) (string, int, string) {
	const bad = "电脑原件目录异常、不可读或没有完整图片。"
	resolved, id := viewerLocation(path, true, nil)
	if id == "" || resolved != path {
		return "", 0, bad
	}
	files, err := safepath.ReadEntries(path)
	if err != nil {
		return "", 0, bad
	}
	var pages ehPageNumbers
	var names []string
	for _, f := range files {
		if v.err() != nil {
			return "", 0, bad
		}
		if strings.HasPrefix(f.Name(), ".") || f.IsDir() {
			continue
		}
		if !f.Type().IsRegular() {
			return "", 0, bad
		}
		switch strings.ToLower(filepath.Ext(f.Name())) {
		case ".part", ".partial", ".tmp", ".crdownload", ".download":
			return "", 0, bad
		}
		if cbz.ImageName(f.Name()) {
			pages.add(f.Name())
		}
		if v.before != 0 {
			names = append(names, f.Name())
		}
	}
	if pages.count == 0 {
		return "", 0, bad
	}
	if pages.gap() {
		return "", 0, "电脑原件图片页码有缺失或重复。"
	}
	if v.before == 0 {
		return "", pages.count, ""
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", 0, bad
	}
	defer root.Close()
	slices.Sort(names)
	versions := []string{path, id}
	var digests []string
	for _, name := range names {
		if v.err() != nil {
			return "", 0, bad
		}
		version, digest, err := v.fileVersion(root, name)
		if err != nil {
			return "", 0, bad
		}
		versions = append(versions, name, version)
		if digest != "" {
			digests = append(digests, name, digest)
		}
	}
	if !sameDirectory(root, path) {
		return "", 0, bad
	}
	key := strconv.FormatInt(v.before, 10) + "." + ehDigest(versions...)
	if v.contents {
		key += "." + ehDigest(digests...)
	}
	return key, pages.count, ""
}

// Reuse the local scanner's volume and timestamp checks. Older files on
// reliable local volumes need no image reads. A fresh file or an unsupported
// clock/filesystem needs a streaming digest even if size and mtime exist.
func (v ehInspection) fileVersion(root *os.Root, name string) (string, string, error) {
	f, err := ehOpenOwned(root, name, false)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	id, change := viewerFileID(f)
	if err != nil || id == "" || info.Size() == 0 && cbz.ImageName(name) {
		return "", "", errEHOwner
	}
	version := ehDigest(id, change, strconv.FormatInt(info.Size(), 10), strconv.FormatInt(info.ModTime().UnixNano(), 10))
	if !v.contents {
		return version, "", nil
	}
	if _, ok := local.SnapshotFile(f, v.before); ok {
		return version, "", nil
	}
	h := sha256.New()
	n, err := io.Copy(h, ehProgressReader{v, f})
	after, updated := viewerFileID(f)
	if err != nil || n != info.Size() || after != id || updated != change {
		return "", "", errEHOwner
	}
	return version, hex.EncodeToString(h.Sum(nil)), nil
}
