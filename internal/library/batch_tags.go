package library

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
)

type BatchTagEdit struct {
	Tags     []TagKey `json:"tags"`
	Replace  bool     `json:"replace"`
	Language string   `json:"language"`
	Category string   `json:"category"`
}

// BatchSetTags returns the number of distinct books changed by the transaction.
func (s *Service) BatchSetTags(gids []string, edit BatchTagEdit) (int, error) {
	if len(gids) == 0 {
		return 0, errors.New("请选择要设置标签的漫画。")
	}
	changed := 0
	err := Write(s, func(tx *sql.Tx, _ Paths) error {
		seen := make(map[string]bool)
		for _, gid := range gids {
			if seen[gid] {
				continue
			}
			seen[gid] = true
			d, err := readDetail(tx, gid)
			if err != nil {
				return err
			}
			before, err := d.packedBook(tx)
			if err != nil {
				return err
			}
			updated, err := applyBatchTags(tx, d, edit)
			if err != nil {
				return err
			}
			if !updated {
				continue
			}
			if err := MarkChanged(tx, before); err != nil {
				return err
			}
			changed++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return changed, nil
}

// Update d for subsequent edits in the same transaction. The caller checks
// for a stale archive after applying all changes to the book.
func applyBatchTags(tx *sql.Tx, d *Detail, edit BatchTagEdit) (bool, error) {
	edit.Language = strings.TrimSpace(edit.Language)
	edit.Category = strings.TrimSpace(edit.Category)
	if len(edit.Tags) == 0 && edit.Language == "" && edit.Category == "" {
		return false, errors.New("请至少填写一项标签、语言或分类。")
	}
	var fields MangaEdit
	if edit.Language != "" && (edit.Replace || strings.TrimSpace(d.Language) == "") {
		fields.Language = &edit.Language
	}
	if edit.Category != "" && (edit.Replace || strings.TrimSpace(d.Category) == "") {
		fields.Category = &edit.Category
	}
	if err := fields.apply(tx, d); err != nil {
		return false, err
	}
	if len(edit.Tags) > 0 {
		selected := make(map[TagKey]bool)
		replaced := make(map[string]bool)
		for _, key := range edit.Tags {
			selected[key] = true
			if edit.Replace {
				replaced[key.Namespace] = true
			}
		}
		// A non-nil draft baseline protects unrelated tags. Include matching
		// keys so their order and origin survive both append and replace.
		original := []TagKey{}
		for _, tag := range d.Tags {
			key := TagKey{tag.Namespace, tag.Name}
			if selected[key] || replaced[key.Namespace] {
				original = append(original, key)
			}
		}
		if err := replaceTags(tx, d, edit.Tags, original); err != nil {
			return false, err
		}
	}
	saved, err := readDetail(tx, d.GID)
	if err != nil {
		return false, err
	}
	if d.Language == saved.Language && d.Category == saved.Category && slices.Equal(d.Tags, saved.Tags) {
		return false, nil
	}
	if err := rememberLocalEdit(tx, d, saved); err != nil {
		return false, err
	}
	*d = *saved
	return true, nil
}
