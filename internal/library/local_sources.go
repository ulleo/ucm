package library

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/local"
)

const localSourceKey = "desktop.local_source:"

func (s *Service) LocalSources() ([]local.Source, error) {
	return readSnapshot(s, readLocalSources)
}

func readLocalSources(db sqliteReader) ([]local.Source, error) {
	rows, err := db.Query("SELECT value FROM config WHERE key GLOB ? ORDER BY key", localSourceKey+"*")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := []local.Source{}
	for rows.Next() {
		var src local.Source
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &src); err != nil {
			return nil, err
		}
		sources = append(sources, src)
	}
	return sources, rows.Err()
}

func readLocalSource(db sqliteReader, id string) (local.Source, error) {
	var data string
	var src local.Source
	err := db.QueryRow("SELECT value FROM config WHERE key=?", localSourceKey+id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return src, errors.New("本地来源不存在，请刷新列表。")
	}
	if err != nil {
		return src, err
	}
	err = json.Unmarshal([]byte(data), &src)
	return src, err
}

func setLocalConfig(tx *sql.Tx, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO config(key,value,updated_at) VALUES(?,?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, string(data), timestamp())
	return err
}

func (s *Service) SaveLocalSource(src local.Source) (local.Source, error) {
	src.Name = strings.TrimSpace(src.Name)
	root, err := absolute(src.Root)
	if err != nil || root == "" || src.Name == "" {
		return local.Source{}, errors.New("请填写本地来源名称和根目录。")
	}
	src.Root = root
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		return local.Source{}, errors.New("本地来源根目录必须是目录。")
	}
	for _, rule := range src.Rules {
		if !fs.ValidPath(rule.Path) || !filepath.IsLocal(filepath.FromSlash(rule.Path)) {
			return local.Source{}, fmt.Errorf("目录规则路径无效：%s", rule.Path)
		}
		switch rule.Mode {
		case "", "auto", "images", "zip", "ignore":
		default:
			return local.Source{}, errors.New("无法识别目录的扫描方式。")
		}
		switch rule.Children {
		case "", "none", "artist", "group", "folder", "series":
		default:
			return local.Source{}, errors.New("无法识别直接子目录的含义。")
		}
	}
	// Opening a writer can persist newly discovered locations. Check the
	// proposed root first, with the current settings pinned.
	if err := s.lockWrite(); err != nil {
		return local.Source{}, err
	}
	defer s.unlockWrite()
	if s.identity != nil {
		if err := isolate(s.outputs(s.current), src.Root); err != nil {
			return local.Source{}, err
		}
	}
	db, p, err := s.openWorking()
	if err != nil {
		return local.Source{}, err
	}
	defer db.Close()
	err = inTransaction(db, func(tx *sql.Tx) error {
		if src.ID == "" {
			src.ID = uuid.NewString()
			if err := checkLocalBoundaries(src, nil); err != nil {
				return err
			}
		} else {
			old, err := readLocalSource(tx, src.ID)
			if err != nil {
				return err
			}
			if err := updateLocalRoot(tx, old, src); err != nil {
				return err
			}
		}
		s.rememberLocals(src.Root)
		if err := s.retainScanSources(p, []string{src.Root}); err != nil {
			return err
		}
		// The logger may write again before the next library operation.
		s.prepareLog(p)
		return setLocalConfig(tx, localSourceKey+src.ID, src)
	})
	if cached := s.preview.Load(); err == nil && cached != nil && cached.preview.Source.ID == src.ID {
		s.preview.Store(nil)
	}
	return src, err
}

func underLocalPath(src local.Source, root, rel string) bool {
	if root == "." {
		return true
	}
	// Compare the ancestor itself. A skipped directory can still have an
	// accessible alias even when its recorded chapter no longer exists.
	levels := strings.Count(rel, "/") - strings.Count(root, "/")
	if levels < 0 {
		return false
	}
	for range levels {
		rel = path.Dir(rel)
	}
	return src.SamePath(root, rel)
}

// A change of drive preserves the original relative paths. Combining or
// splitting already accepted pictures would break those book identities.
func checkLocalBoundaries(src local.Source, books []localBook) error {
	rules := local.IndexRules(src)
	var conflicts []string
	if dir := rules.DuplicatePath(); dir != "" {
		conflicts = append(conflicts, "目录规则重复："+dir)
	}
	for _, b := range books {
		if b.Record.SourceID == src.ID && !rules.PreservesBoundary(b.Record) {
			conflicts = append(conflicts, b.Record.Path+" · "+b.GID)
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("请勿重复设置目录规则或合并、拆分已导入的作品：\n%s", strings.Join(conflicts, "\n"))
	}
	return nil
}

func updateLocalRoot(tx *sql.Tx, old, src local.Source) error {
	books, err := readLocalBooks(tx)
	if err != nil {
		return err
	}
	if err := checkLocalBoundaries(src, books); err != nil {
		return err
	}
	for _, b := range books {
		r := b.Record
		if r.SourceID != src.ID {
			continue
		}
		if old.Root != src.Root {
			if !fs.ValidPath(r.Path) || !filepath.IsLocal(filepath.FromSlash(r.Path)) {
				return errors.New("本地漫画的相对路径无效。")
			}
			path := filepath.Join(src.Root, filepath.FromSlash(r.Path))
			if _, err := tx.Exec("UPDATE manga SET source_path=?,updated_at=? WHERE gid=?", path, timestamp(), b.GID); err != nil {
				return err
			}
		}
	}
	return nil
}
