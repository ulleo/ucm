package library

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/ulleo/ucm/internal/cbz"
)

type TagSyncResult struct {
	Total    int      `json:"total"`
	Imported int      `json:"imported"`
	Updated  int      `json:"updated"`
	Errors   []string `json:"errors"`
}

// Keep file order for definition IDs, tie-breaking and error reporting.
// As in a Python dict, a duplicate key replaces the value at its first position.
func readTranslations(path string) ([]string, map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	if !utf8.Valid(data) || !json.Valid(data) || bytes.TrimSpace(data)[0] != '{' {
		return nil, nil, errors.New("翻译文件应为 UTF-8 编码的 JSON 对象。")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	decoder.Token() // opening brace, validated above
	var keys []string
	entries := make(map[string]any)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, nil, err
		}
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, nil, err
		}
		k := key.(string)
		if _, ok := entries[k]; !ok {
			keys = append(keys, k)
		}
		entries[k] = value
	}
	return keys, entries, nil
}

func (s *Service) SyncTags() (TagSyncResult, error) {
	return s.syncTags("")
}

// ImportTranslations uses the selected file for this transaction only.
func (s *Service) ImportTranslations(path string) (TagSyncResult, error) {
	if strings.TrimSpace(path) == "" {
		return TagSyncResult{Errors: []string{}}, errors.New("请选择标签翻译文件。")
	}
	return s.syncTags(path)
}

func (s *Service) syncTags(selected string) (TagSyncResult, error) {
	result := TagSyncResult{Errors: []string{}}
	started := false
	err := Write(s, func(tx *sql.Tx, p Paths) error {
		started = true
		path := cmp.Or(selected, p.Translations)
		keys, entries, err := readTranslations(path)
		if err != nil {
			message := "无法读取标签翻译文件。" + err.Error()
			if os.IsNotExist(err) {
				message = "找不到标签翻译文件，请点「导入标签翻译」重新选择 JSON 文件。"
			}
			result.Errors = append(result.Errors, message)
			return nil
		}
		result.Total = len(keys)
		now := timestamp()
		var changed []int
		for _, key := range keys {
			display, ok := entries[key].(string)
			if !ok {
				result.Errors = append(result.Errors, "译名须为文本，已跳过「"+key+"」。")
				continue
			}
			if display == "名称" || display == "----" {
				continue
			}
			ns, name, ok := strings.Cut(key, ":")
			if !ok {
				result.Errors = append(result.Errors, "标签「"+key+"」缺少命名空间或分隔符，已跳过。")
				continue
			}
			d := TagDefinition{TagKey: TagKey{Namespace: ns, Name: name}}
			err := tx.QueryRow("SELECT id,display_name FROM tag_definitions WHERE namespace=? AND name=?", ns, name).Scan(&d.ID, &d.DisplayName)
			if errors.Is(err, sql.ErrNoRows) {
				if _, err := tx.Exec(`INSERT INTO tag_definitions(namespace,name,display_name,source,created_at,updated_at)
                    VALUES(?,?,?,'ehtagtranslation',?,?)`, ns, name, display, now, now); err != nil {
					return err
				}
				result.Imported++
				continue
			}
			if err != nil {
				return err
			}
			if d.DisplayName != nil && *d.DisplayName == display {
				continue
			}
			outputChanged, err := d.setTranslation(tx, display)
			if err != nil {
				return err
			}
			result.Updated++
			if outputChanged {
				changed = append(changed, d.ID)
			}
		}
		return markTranslationChanges(tx, changed)
	})
	// The legacy sync summary reports attempted counts even on rollback.
	if started && err != nil {
		result.Errors = append(result.Errors, "写入工作库失败，本次译名更改均未保存。"+err.Error())
		return result, nil
	}
	return result, err
}

func markTranslationChanges(tx *sql.Tx, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE manga SET status='organized',updated_at=?
        WHERE status='packed' AND gid IN (
            SELECT manga_gid FROM tags WHERE tag_def_id IN (SELECT value FROM json_each(?))
        )`, timestamp(), string(data))
	return err
}

// setTranslation reports whether this changes the generated ComicInfo.
func (d *TagDefinition) setTranslation(tx *sql.Tx, display string) (bool, error) {
	if _, err := tx.Exec("UPDATE tag_definitions SET display_name=?,updated_at=? WHERE id=?", display, timestamp(), d.ID); err != nil {
		return false, err
	}
	var old string
	if d.DisplayName != nil {
		old = *d.DisplayName
	}
	d.DisplayName = &display
	return cbz.FormatTag(d.Namespace, d.Name, old) != cbz.FormatTag(d.Namespace, d.Name, display), nil
}

func (s *Service) UpdateTagDefinition(id int, display *string) (*TagDefinition, error) {
	var updated *TagDefinition
	err := Write(s, func(tx *sql.Tx, _ Paths) error {
		d := TagDefinition{ID: id}
		err := tx.QueryRow("SELECT namespace,name,display_name,source FROM tag_definitions WHERE id=?", id).Scan(&d.Namespace, &d.Name, &d.DisplayName, &d.Source)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		updated = &d
		if display == nil || d.DisplayName != nil && *display == *d.DisplayName {
			return nil
		}
		changed, err := d.setTranslation(tx, *display)
		if err != nil || !changed {
			return err
		}
		return markTranslationChanges(tx, []int{id})
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
