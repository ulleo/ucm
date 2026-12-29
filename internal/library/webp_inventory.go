package library

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/tasks"
)

const webPInventoryPhase = "webp_inventory"

type WebPItem struct {
	GID      string `json:"gid"`
	Title    string `json:"title"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Status   string `json:"status"`
	Backup   bool   `json:"backup"`
	Problem  string `json:"problem"`
	checksum string
	payload  string
}

type WebPInventory struct {
	Items        []WebPItem `json:"items"`
	BackupDir    string     `json:"backup_dir"`
	id, root     string
	rootInfo     os.FileInfo
	descriptions targetDescriptionCache
}

// Rebuild the conflict index on each run, including unregistered CBZs.
// Keep the preview read-only: target scanning would also change registrations.
type webPLibrary struct {
	*packSession
	paths    Paths
	disk     packStorage
	backups  *webPBackups
	trial    bool
	lib      *cbz.Library
	rootInfo os.FileInfo
	files    map[string]targetCandidate
}

func openWebPLibrary(db *sql.DB, p Paths, report tasks.Report, check targetCheck) (*webPLibrary, error) {
	if p.Kavita == "" {
		return nil, errors.New("请先在设置中选择目标书库。")
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	session := &packSession{Conn: conn}
	lib, err := session.checkPaths(session, p)
	if err != nil {
		conn.Close()
		return nil, err
	}
	info, err := os.Stat(lib.Root())
	if err != nil || !info.IsDir() {
		conn.Close()
		return nil, errors.New("目标书库不可用，请检查磁盘。")
	}
	inv, err := inventoryTarget(lib.Root(), report, check)
	if err != nil {
		conn.Close()
		return nil, err
	}
	files := make(map[string]targetCandidate, len(inv.files))
	for _, f := range inv.files {
		files[f.dest] = f
	}
	return &webPLibrary{packSession: session, paths: p, lib: lib, rootInfo: info, files: files}, nil
}

func (s *Service) StartWebPInventory() (string, error) {
	return s.startTask(webPInventoryPhase, func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		descriptions := make(targetDescriptionCache)
		l, err := openWebPLibrary(db, p, report, targetCheck{save: descriptions})
		if err != nil {
			return tasks.Result{}, err
		}
		defer l.Close()
		inv, err := l.inventory(report)
		if err != nil {
			return tasks.Result{}, err
		}
		progress, _ := s.tasks.Progress("")
		inv.id = progress.ID
		inv.descriptions = descriptions
		inv.BackupDir = s.webPBackup
		s.webp.Store(&inv)
		return tasks.Result{Total: len(inv.Items)}, nil
	})
}

func (s *Service) WebPInventoryResult(id string) (WebPInventory, error) {
	inv := s.webp.Load()
	if inv == nil || inv.id != id {
		return WebPInventory{}, errors.New("书库盘点已失效，请重新盘点。")
	}
	result := *inv
	result.Items = append([]WebPItem{}, inv.Items...)
	return result, nil
}

func (l *webPLibrary) inventory(report tasks.Report) (WebPInventory, error) {
	inv := WebPInventory{root: l.lib.Root(), rootInfo: l.rootInfo}
	rows, err := l.Query("SELECT gid,coalesce(nullif(final_title,''),title,''),coalesce(packed_path,'') FROM manga WHERE status='packed' AND "+rootQuery+"=?2 ORDER BY gid", initialArchiveRoot, inv.root)
	if err != nil {
		return inv, err
	}
	defer rows.Close()
	for rows.Next() {
		var item WebPItem
		if err := rows.Scan(&item.GID, &item.Title, &item.Path); err != nil {
			return inv, err
		}
		inv.Items = append(inv.Items, item)
	}
	if err := rows.Err(); err != nil {
		return inv, err
	}
	return inv, l.inspectItems(inv.Items, report)
}

const webPInventoryLimit = 8

// Each worker owns one result slot. Keep the conflict index read-only,
// serialize progress and wait for all readers before releasing the connection.
func (l *webPLibrary) inspectItems(items []WebPItem, report tasks.Report) error {
	if len(items) == 0 {
		return nil
	}
	report(0, len(items), "正在核对 "+items[0].Title)
	var workers sync.WaitGroup
	var mu sync.Mutex
	var next, completed int
	var failed error
	take := func() *WebPItem {
		mu.Lock()
		defer mu.Unlock()
		if failed != nil || next == len(items) {
			return nil
		}
		item := &items[next]
		next++
		return item
	}
	for range min(webPInventoryLimit, runtime.GOMAXPROCS(0), len(items)) {
		workers.Go(func() {
			for item := take(); item != nil; item = take() {
				err := l.inspectItem(item)
				mu.Lock()
				if err != nil {
					if failed == nil {
						failed = err
					}
				} else {
					completed++
					report(completed, len(items), "已核对 "+item.Title)
				}
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	return failed
}

func (l *webPLibrary) inspectItem(item *WebPItem) error {
	old, err := l.lookupWebP(item.GID)
	if err == nil {
		err = old.inspectInventory()
	}
	if err != nil {
		item.Status, item.Problem = "error", err.Error()
		return nil
	}
	item.Bytes = old.file.info.Size()
	if old.info.Ready {
		item.Status = "skip"
		return nil
	}
	matched, err := webPOriginalMatches(l, old.book, old.info)
	if err != nil {
		return err
	}
	item.Status, item.Backup = "ready", !matched
	item.checksum, item.payload = old.checksum, old.info.Payload
	return nil
}

type webPArchive struct {
	book                 cbz.Book
	file                 archivePath
	info                 webPInspection
	checksum, registered string
}

func (l *webPLibrary) registered(gid string) (webPArchive, error) {
	old, err := l.lookupWebP(gid)
	if err == nil {
		old.info, old.checksum, err = verifyWebPArchive(old.file, old.book, old.registered)
	}
	return old, err
}

func (l *webPLibrary) lookupWebP(gid string) (webPArchive, error) {
	var old webPArchive
	b, err := cbz.Load(l, gid)
	if err != nil {
		return old, err
	}
	root, err := archiveRoot(l, gid)
	if err != nil {
		return old, err
	}
	if root != l.lib.Root() || b.Status != "packed" || !b.MatchesPath(b.PackedPath) {
		return old, errors.New("入库状态、所属书库或整理结果已变化，请重新盘点。")
	}
	dest, err := l.lib.Resolve(gid, b.PackedPath)
	if err != nil {
		return old, err
	}
	c, found := l.files[dest]
	if !found || !c.unchanged() {
		return old, errors.New("未找到可核验的已登记 CBZ，或文件已变化。")
	}
	if c.problem != nil {
		return old, c.problem
	}
	if c.gid != gid {
		return old, errUnknownArchive
	}
	if err := checkCandidate(l, c.archivePath); err != nil {
		return old, err
	}
	expected, err := archivePayload(l, gid)
	if err != nil {
		return old, err
	}
	if expected == "" && strings.HasPrefix(gid, "local:") {
		return old, errors.New("本地 CBZ 缺少已登记的内容指纹，请先核对原件和书库。")
	}
	old.book, old.file, old.registered = b, c.archivePath, expected
	old.file.rel = b.PackedPath
	return old, nil
}

func checkWebPDescription(z *zip.Reader, path archivePath, b cbz.Book) error {
	doc, xml, err := readTargetDescription(z)
	if err != nil {
		return err
	}
	if doc.IDs[0] != b.GID || !bytes.Equal(xml, b.ComicInfo) {
		return fmt.Errorf("%s 的 ComicInfo 与工作库不一致", filepath.Base(path.dest))
	}
	return nil
}

// Check the actual ZIP too. Payload identities intentionally ignore such
// changes as recompression, but an earlier confirmation must not cover them.
func verifyWebPArchive(path archivePath, b cbz.Book, expected string) (webPInspection, string, error) {
	var info webPInspection
	f, z, err := path.openArchive()
	if err != nil {
		return info, "", err
	}
	defer f.Close()
	if err := checkWebPDescription(z, path, b); err != nil {
		return info, "", err
	}
	info, err = inspectWebP(z, b, expected)
	if err != nil {
		return info, "", err
	}
	sum, err := archiveChecksum(f)
	return info, sum, err
}

func archiveChecksum(file *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
