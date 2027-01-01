package library

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
	"github.com/ulleo/ucm/internal/tasks"
)

type targetCandidate struct {
	archivePath
	gid     string
	problem error
}

type targetInventory struct {
	files      []targetCandidate
	gaps       []string
	paths, ids map[string]int
	reused     int
}

var errInventoryStopped = errors.New("已停止盘点")

// Only a successfully decoded, single GID is reusable. Path and GID
// conflicts depend on the other files present on this particular walk.
type cachedDescription struct {
	version local.FileSnapshot
	gid     string
}

type targetDescriptionCache map[string]cachedDescription

type targetCheck struct {
	save, reuse targetDescriptionCache
	stopped     func() bool
}

// Count every readable Gid before claiming any candidate. Even an archive
// rejected for duplicate descriptions or a bad page can conflict with another.
func inventoryTarget(root string, report tasks.Report, check targetCheck) (targetInventory, error) {
	inv := targetInventory{paths: make(map[string]int), ids: make(map[string]int)}
	before := time.Now().Unix()
	seen := 0
	if check.reuse != nil {
		report(0, 0, "正在复核书库变化")
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if check.stopped != nil && check.stopped() {
			return errInventoryStopped
		}
		if err != nil {
			inv.gaps = append(inv.gaps, fmt.Sprintf("%s 未核验：%v", path, err))
			return nil
		}
		if entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 || path == root && !entry.IsDir() {
			inv.gaps = append(inv.gaps, path+" 未核验：非普通目录或链接，已跳过")
			return nil
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".cbz") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		// A file can disappear or become unreadable before it enters inv.files.
		seen++
		c := targetCandidate{archivePath: archivePath{rel: rel, dest: path}}
		inv.paths[safepath.Key(rel)]++
		c.info, c.problem = entry.Info()
		var ids []string
		// WalkDir skips links. A hit contributes only the GID to conflict
		// detection. Selected paths are resolved and verified independently.
		if saved, ok := check.reuse[path]; ok && c.problem == nil && c.info.Mode().IsRegular() && saved.version.MatchesPath(path) {
			ids = []string{saved.gid}
			inv.reused++
			if seen == 1 || seen%100 == 0 {
				report(seen, 0, fmt.Sprintf("正在复核书库变化 · 已复用 %d 本的编号", inv.reused))
			}
		} else {
			if check.reuse == nil {
				report(seen, 0, "正在盘点 "+rel)
			} else {
				report(seen, 0, "正在复核书库变化 · 重读 "+rel)
			}
			if c.problem == nil {
				ids, c.problem = c.inspect(check.save, before)
			}
		}
		for _, id := range ids {
			inv.ids[strings.TrimSpace(id)]++
		}
		if c.problem == nil {
			c.gid = ids[0]
		}
		if errors.Is(c.problem, fs.ErrPermission) || errors.Is(c.problem, fs.ErrNotExist) {
			inv.gaps = append(inv.gaps, fmt.Sprintf("%s 未核验：%v", path, c.problem))
		} else {
			inv.files = append(inv.files, c)
		}
		return nil
	})
	if err != nil {
		return targetInventory{}, err
	}
	for i := range inv.files {
		c := &inv.files[i]
		if c.problem == nil {
			switch {
			case inv.paths[safepath.Key(c.rel)] > 1:
				c.problem = errors.New("书库路径冲突，请核对文件名大小写或别名")
			case inv.ids[c.gid] > 1:
				c.problem = fmt.Errorf("%s 对应多份 CBZ，请核对后重新扫描", c.gid)
			}
		}
	}
	return inv, nil
}

func (c *targetCandidate) inspect(save targetDescriptionCache, before int64) ([]string, error) {
	if c.info == nil || !c.info.Mode().IsRegular() {
		return nil, errors.New("CBZ 不是普通文件，已跳过链接")
	}
	actual, err := safepath.Physical(c.dest)
	if err != nil || actual != c.dest {
		return nil, errors.New("CBZ 路径存在重定向")
	}
	f, err := os.Open(c.dest)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var version local.FileSnapshot
	var stable bool
	if save != nil {
		version, stable = local.SnapshotFile(f, before)
	}
	z, err := c.archiveReader(f)
	if err != nil {
		return nil, err
	}
	doc, raw, err := readTargetDescription(z)
	if err != nil && raw != nil {
		// Attribute the failure even after a move. The error still blocks
		// verification, reuse and changes to the registered path.
		c.gid = doc.IDs[0]
	}
	if err == nil && stable && version.Matches(f) {
		save[c.dest] = cachedDescription{version, doc.IDs[0]}
	}
	return doc.IDs, err
}

// A rejected file can still have a matching Gid. Until a rescan settles its
// ownership, that Gid alone must not authorize replacing or deleting it.
func reviewKey(dest string) string {
	return "desktop.archive_review:" + safepath.Key(dest)
}

func protectCandidate(tx *sql.Tx, dest string) error {
	_, err := tx.Exec(`INSERT INTO config(key,value,updated_at) VALUES(?,'1',?) ON CONFLICT(key) DO NOTHING`, reviewKey(dest), timestamp())
	return err
}

func clearReview(tx *sql.Tx, dest string) (int64, error) {
	result, err := tx.Exec("DELETE FROM config WHERE key=?", reviewKey(dest))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func checkCandidate(db sqliteReader, path archivePath) error {
	if path.info == nil {
		return nil
	}
	return checkReview(db, path.dest)
}

func reviewPending(db sqliteReader, dest string) (bool, error) {
	var blocked bool
	err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM config WHERE key=?)", reviewKey(dest)).Scan(&blocked)
	return blocked, err
}

func checkReview(db sqliteReader, dest string) error {
	blocked, err := reviewPending(db, dest)
	if err != nil {
		return err
	}
	if blocked {
		return fmt.Errorf("CBZ 归属待核对，请检查后重新扫描目标书库：%s", dest)
	}
	return nil
}

func (c archivePath) unchanged() bool {
	info, err := os.Lstat(c.dest)
	return err == nil && sameVersion(c.info, info) && singleLink(c.dest, info)
}
