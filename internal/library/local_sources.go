package library

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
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
	seen := make(map[string]bool)
	for _, rule := range src.Rules {
		if !fs.ValidPath(rule.Path) || !filepath.IsLocal(filepath.FromSlash(rule.Path)) || seen[rule.Path] {
			return local.Source{}, fmt.Errorf("目录规则路径无效或重复：%s", rule.Path)
		}
		seen[rule.Path] = true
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
	err = Write(s, func(tx *sql.Tx, p Paths) error {
		if src.ID == "" {
			src.ID = uuid.NewString()
		} else if _, err := readLocalSource(tx, src.ID); err != nil {
			return err
		}
		if err := s.retainScanSources(p, []string{src.Root}); err != nil {
			return err
		}
		return setLocalConfig(tx, localSourceKey+src.ID, src)
	})
	return src, err
}
