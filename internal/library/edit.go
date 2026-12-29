package library

import (
	"bytes"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

// Nil means omitted. Empty optional text clears the stored value.
type MangaEdit struct {
	IsSpecial     *bool    `json:"is_special"`
	URL           *string  `json:"url"`
	OriginalTags  []TagKey `json:"original_tags"`
	Tags          []TagKey `json:"tags"`
	Status        *string  `json:"status"`
	Title         *string  `json:"title"`
	TitleJapanese *string  `json:"title_japanese"`
	FinalTitle    *string  `json:"final_title"`
	SubTitle      *string  `json:"sub_title"`
	Notes         *string  `json:"notes"`
	Language      *string  `json:"language"`
	Category      *string  `json:"category"`
}

func (s *Service) SaveManga(gid string, edit MangaEdit) (*Detail, error) {
	var saved *Detail
	err := Write(s, func(tx *sql.Tx, _ Paths) error {
		d, err := readDetail(tx, gid)
		if err != nil {
			return err
		}
		before, err := d.packedBook(tx)
		if err != nil {
			return err
		}
		if err := edit.apply(tx, d); err != nil {
			return err
		}
		if edit.Tags != nil {
			if err := replaceTags(tx, d, edit.Tags, edit.OriginalTags); err != nil {
				return err
			}
		}
		if err := MarkChanged(tx, before); err != nil {
			return err
		}
		saved, err = readDetail(tx, gid)
		if err != nil {
			return err
		}
		return rememberLocalEdit(tx, d, saved)
	})
	if err != nil {
		return nil, err
	}
	saved.checkSource()
	return saved, nil
}

// Compare the committed draft with the snapshot immediately before the edit.
// A stale editor can omit automatic tags added after the draft was opened.
func rememberLocalEdit(tx *sql.Tx, before, after *Detail) error {
	if !strings.HasPrefix(before.GID, "local:") {
		return nil
	}
	r, err := loadLocalRecord(tx, before.GID)
	if err != nil {
		return err
	}
	changed := false
	field := func(key, old, current string) {
		if old != current && !slices.Contains(r.Manual, key) {
			r.Manual = append(r.Manual, key)
			changed = true
		}
	}
	field("title", before.Title, after.Title)
	field("language", before.Language, after.Language)
	field("category", before.Category, after.Category)
	field("notes", before.Notes, after.Notes)
	field("url", before.URL, after.URL)
	delta := map[local.Tag]int{}
	for _, tag := range before.Tags {
		delta[local.Tag{Namespace: tag.Namespace, Name: tag.Name}]--
	}
	for _, tag := range after.Tags {
		delta[local.Tag{Namespace: tag.Namespace, Name: tag.Name}]++
	}
	for tag, n := range delta {
		excluded := slices.Contains(r.Excluded, tag)
		if n < 0 && !excluded {
			r.Excluded = append(r.Excluded, tag)
			changed = true
		} else if n > 0 && excluded {
			r.Excluded = slices.DeleteFunc(r.Excluded, func(t local.Tag) bool { return t == tag })
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return saveLocalRecord(tx, before.GID, r)
}

func (e MangaEdit) apply(tx *sql.Tx, d *Detail) error {
	var sets []string
	var args []any
	field := func(name, original string, value *string) {
		if value == nil || *value == original {
			return
		}
		sets = append(sets, name+"=?")
		if name != "title" && *value == "" {
			args = append(args, nil)
		} else {
			args = append(args, *value)
		}
	}
	if e.IsSpecial != nil && *e.IsSpecial != d.IsSpecial {
		if *e.IsSpecial && len(d.Series) == 0 {
			return errors.New("只有系列成员才能标记特典。")
		}
		sets = append(sets, "is_special=?")
		args = append(args, *e.IsSpecial)
	}
	field("title", d.Title, e.Title)
	field("title_japanese", d.TitleJapanese, e.TitleJapanese)
	field("final_title", d.FinalTitle, e.FinalTitle)
	field("sub_title", d.SubTitle, e.SubTitle)
	field("notes", d.Notes, e.Notes)
	field("category", d.Category, e.Category)
	field("language", d.Language, e.Language)
	if e.URL != nil {
		var current string
		if err := tx.QueryRow("SELECT coalesce(url,'') FROM manga WHERE gid=?", d.GID).Scan(&current); err != nil {
			return err
		}
		field("url", current, e.URL)
	}
	if e.Status != nil {
		switch *e.Status {
		case "packed": // Ignore an obsolete form echoing the previous status.
		case "pending", "organized", "error":
			field("status", d.Status, e.Status)
		default:
			return errors.New("不支持该整理状态。")
		}
	}
	if len(sets) == 0 {
		return nil
	}
	_, err := tx.Exec("UPDATE manga SET "+strings.Join(sets, ",")+", updated_at=? WHERE gid=?", append(args, timestamp(), d.GID)...)
	return err
}

func timestamp() string { return time.Now().UTC().Format("2006-01-02 15:04:05.000000") }

// Capture output before changing fields or tags that can invalidate a CBZ.
func (d *Detail) packedBook(tx *sql.Tx) (cbz.Book, error) {
	if d.Status != "packed" {
		return cbz.Book{}, nil
	}
	return cbz.Load(tx, d.GID)
}

// MarkChanged compares actual pack output in the caller's write transaction.
func MarkChanged(tx *sql.Tx, before cbz.Book) error {
	if before.Status != "packed" {
		return nil
	}
	changed, err := packedOutputChanged(tx, before)
	if err != nil || !changed {
		return err
	}
	return MarkStale(tx, before.GID)
}

func packedOutputChanged(tx *sql.Tx, before cbz.Book) (bool, error) {
	after, err := cbz.Load(tx, before.GID)
	if err != nil {
		return false, err
	}
	return !slices.Equal(before.Candidates, after.Candidates) || !bytes.Equal(before.ComicInfo, after.ComicInfo), nil
}

// MarkStale keeps the old archive path available for a later rebuild.
func MarkStale(tx *sql.Tx, gid string) error {
	_, err := tx.Exec("UPDATE manga SET status='organized',updated_at=? WHERE gid=? AND status='packed'", timestamp(), gid)
	return err
}

type TagKey struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// Preserve the row order (and therefore ComicInfo order) of retained tags.
func replaceTags(tx *sql.Tx, d *Detail, keys, original []TagKey) error {
	// A draft describes additions and removals against the tags the user saw.
	// Keep concurrent additions and don't re-create removed automatic tags as manual.
	known := make(map[TagKey]bool)
	for _, k := range original {
		known[k] = true
	}
	wanted := make(map[TagKey]bool)
	for _, k := range keys {
		if strings.TrimSpace(k.Namespace) == "" || strings.TrimSpace(k.Name) == "" {
			return errors.New("请输入标签命名空间和名称。")
		}
		wanted[k] = true
	}
	for _, tag := range d.Tags {
		key := TagKey{tag.Namespace, tag.Name}
		if wanted[key] && original != nil && !known[key] && tag.Origin != "manual" {
			if _, err := tx.Exec("UPDATE tags SET origin='manual' WHERE id=?", tag.ID); err != nil {
				return err
			}
		}
		if wanted[key] || original != nil && !known[key] {
			delete(wanted, key)
			continue
		}
		if _, err := tx.Exec("DELETE FROM tags WHERE id=?", tag.ID); err != nil {
			return err
		}
	}
	for _, k := range keys {
		if !wanted[k] || known[k] {
			continue
		}
		delete(wanted, k)
		if err := addManualTag(tx, d.GID, k); err != nil {
			return err
		}
	}
	return nil
}

func addManualTag(tx *sql.Tx, gid string, k TagKey) error {
	now := timestamp()
	if _, err := tx.Exec(`INSERT INTO tag_definitions(namespace,name,source,created_at,updated_at)
    VALUES(?,?,'user',?,?) ON CONFLICT(namespace,name) DO NOTHING`, k.Namespace, k.Name, now, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO tags(manga_gid,tag_def_id,origin,created_at)
    SELECT ?,id,'manual',? FROM tag_definitions WHERE namespace=? AND name=?`, gid, now, k.Namespace, k.Name); err != nil {
		return err
	}
	return nil
}

func (s *Service) SetTagManual(gid string, key TagKey, manual bool) (*Detail, error) {
	var saved *Detail
	err := Write(s, func(tx *sql.Tx, _ Paths) error {
		result, err := tx.Exec(`UPDATE tags SET origin=CASE WHEN ? THEN 'manual' WHEN manga_gid GLOB 'local:*' THEN 'local' END
   WHERE manga_gid=? AND tag_def_id=(SELECT id FROM tag_definitions WHERE namespace=? AND name=?)`, manual, gid, key.Namespace, key.Name)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("未找到漫画的标签，请刷新详情。")
		}
		saved, err = readDetail(tx, gid)
		return err
	})
	if err != nil {
		return nil, err
	}
	saved.checkSource()
	return saved, nil
}
