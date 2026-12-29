package library

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"modernc.org/sqlite"
)

var (
	unreadable  = errors.New("无法读取整理库，请确认文件存在并有读取权限。")
	unsupported = errors.New("不支持此数据库结构，请选择 ucm 的整理库。")
)

type Stats struct {
	Total     int `json:"total"`
	Pending   int `json:"pending"`
	Organized int `json:"organized"`
	Packed    int `json:"packed"`
	Error     int `json:"error"`
}

type listFilter struct {
	keyword, status, source string
	tag                     *TagKey
	order                   ListOrder
}

type ListOrder struct {
	Key        string `json:"key"`
	Descending bool   `json:"descending"`
}

// Like the in-memory lists, compare Chinese text and embedded numbers before
// paginating. Collators keep scratch space, so concurrent reads need their own.
func init() {
	pool := sync.Pool{New: func() any {
		return collate.New(language.SimplifiedChinese, collate.Numeric, collate.Loose)
	}}
	sqlite.MustRegisterCollationUtf8("ucm_list", func(a, b string) int {
		c := pool.Get().(*collate.Collator)
		result := c.CompareString(a, b)
		pool.Put(c)
		return result
	})
}

func (o ListOrder) orderBy(hasCreatedAt bool) (string, error) {
	var field string
	switch o.Key {
	case "", "created_at":
		field = "updated_at"
		if hasCreatedAt {
			field = "created_at"
		}
		if o.Key == "" {
			return field + " DESC, rowid", nil
		}
		field = "nullif(" + field + ",'')"
	case "title":
		field = "coalesce(nullif(final_title,''),nullif(title,''),gid) COLLATE ucm_list"
	case "status":
		field = "CASE status WHEN 'pending' THEN 1 WHEN 'organized' THEN 2 WHEN 'packed' THEN 3 WHEN 'error' THEN 4 END"
	case "category":
		field = "nullif(category,'') COLLATE ucm_list"
	case "language":
		field = "nullif(language,'') COLLATE ucm_list"
	case "gid":
		field = "gid COLLATE ucm_list"
	default:
		return "", errors.New("不支持的漫画排序字段。")
	}
	if o.Descending {
		field += " DESC"
	}
	return field + " NULLS LAST, rowid", nil
}

func (s *Service) Search(number int, keyword, status string) (*Page, error) {
	return s.search(number, listFilter{keyword: keyword, status: status})
}

func (s *Service) SearchByTag(number int, key TagKey, status string) (*Page, error) {
	return s.search(number, listFilter{tag: &key, status: status})
}

// Source is either an origin type ("local" or "ehv") or the ID behind a
// named source. Renaming a source need not rewrite any books.
func (s *Service) SearchSource(number int, keyword, status, source string, tag *TagKey) (*Page, error) {
	return s.search(number, listFilter{keyword: keyword, status: status, source: source, tag: tag})
}

func (s *Service) SearchSorted(number int, keyword, status, source string, tag *TagKey, order ListOrder) (*Page, error) {
	return s.search(number, listFilter{keyword: keyword, status: status, source: source, tag: tag, order: order})
}

func (s *Service) search(number int, filter listFilter) (*Page, error) {
	return readSnapshot(s, func(db sqliteReader) (*Page, error) {
		page, err := queryPage(db, s.path, number, filter)
		if err == nil {
			page.Writable = s.identity != nil
		}
		return page, err
	})
}

func readPage(path string, number int) (*Page, error) {
	db, err := openReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return queryPage(db, path, number, listFilter{})
}

var tagImage = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)

// Match the text shown in the editor, excluding Markdown image URLs and alt text.
func tagSearchText(value string) string {
	if strings.Contains(value, "![") {
		value = tagImage.ReplaceAllString(value, "")
	}
	return strings.TrimSpace(value)
}

func matchingTagIDs(db sqliteReader, keyword string) ([]int, error) {
	// Only inspect definitions in use, once each, even for very common tags.
	rows, err := db.Query(`SELECT id,name,coalesce(display_name,'') FROM tag_definitions
        WHERE id IN (SELECT tag_def_id FROM tags)`)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()
	query := strings.ToLower(keyword)
	var ids []int
	for rows.Next() {
		var id int
		var name, display string
		if err := rows.Scan(&id, &name, &display); err != nil {
			return nil, unsupported
		}
		if strings.Contains(strings.ToLower(tagSearchText(name)), query) ||
			strings.Contains(strings.ToLower(tagSearchText(display)), query) {
			ids = append(ids, id)
		}
	}
	if rows.Err() != nil {
		return nil, unreadable
	}
	return ids, nil
}

func (f listFilter) where(db sqliteReader, japanese, tags bool) (string, []any, error) {
	if f.tag != nil {
		if !tags {
			return "WHERE 0", nil, nil
		}
		const where = `WHERE (?1 = '' OR status = ?1) AND gid IN (
            SELECT manga_gid FROM tags WHERE tag_def_id IN (
                SELECT id FROM tag_definitions WHERE namespace = ?2 AND name = ?3))`
		return where, []any{f.status, f.tag.Namespace, f.tag.Name}, nil
	}
	// Accept a copied GID or its number without changing the literal substring query.
	gid := strings.ToLower(strings.TrimSpace(f.keyword))
	if !strings.HasPrefix(gid, "local:") && !strings.HasPrefix(gid, "ehv:") {
		gid = "ehv:" + gid
	}
	args := []any{f.keyword, f.status, gid}
	// instr treats %, _, and backslashes literally.
	match := `?1 = '' OR gid = ?3 OR instr(lower(title),lower(?1)) OR instr(lower(final_title),lower(?1))`
	if japanese {
		match += ` OR instr(lower(title_japanese),lower(?1))`
	}
	if tags && f.keyword != "" {
		ids, err := matchingTagIDs(db, f.keyword)
		if err != nil {
			return "", nil, err
		}
		if len(ids) > 0 {
			data, err := json.Marshal(ids)
			if err != nil {
				return "", nil, err
			}
			// A set of GIDs keeps counts and pagination independent of tag multiplicity.
			match += ` OR gid IN (SELECT manga_gid FROM tags WHERE tag_def_id IN (SELECT value FROM json_each(?4)))`
			args = append(args, string(data))
		}
	}
	return `WHERE (` + match + `) AND (?2 = '' OR status = ?2)`, args, nil
}

// Both the desktop and Python libraries write UTC timestamps without an offset.
func listCreatedAt(value string) string {
	if value == "" {
		return ""
	}
	value = strings.Replace(value, " ", "T", 1)
	for _, layout := range []string{"2006-01-02T15:04:05", time.RFC3339Nano, time.DateOnly} {
		if added, err := time.Parse(layout, value); err == nil {
			return added.UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}

func queryPage(db sqliteReader, path string, number int, filter listFilter) (*Page, error) {
	if number < 1 {
		return nil, errors.New("页码必须大于零。")
	}
	page := Page{Name: filepath.Base(path), Page: number, PageSize: 20, Items: []Manga{}}
	stats := &page.Stats
	// Some read-only libraries have just the basic manga columns.
	var hasCreatedAt, japanese, tags bool
	err := db.QueryRow(`SELECT
        EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='created_at'),
        EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='title_japanese'),
        (SELECT count(*) FROM sqlite_schema WHERE type='table' AND lower(name) IN ('tags','tag_definitions'))=2`).
		Scan(&hasCreatedAt, &japanese, &tags)
	if err != nil {
		return nil, unsupported
	}
	order, err := filter.order.orderBy(hasCreatedAt)
	if err != nil {
		return nil, err
	}
	where, args, err := filter.where(db, japanese, tags)
	if err != nil {
		return nil, err
	}
	switch filter.source {
	case "":
	case "ehv", "local":
		where += " AND gid GLOB ?"
		args = append(args, filter.source+":*")
	default:
		where += ` AND gid GLOB 'local:*' AND EXISTS (
            SELECT 1 FROM config WHERE key=?||manga.gid AND json_extract(value,'$.source_id')=?)`
		args = append(args, localBookKey, filter.source)
	}
	err = db.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER(WHERE status='pending'),
        COUNT(*) FILTER(WHERE status='organized'), COUNT(*) FILTER(WHERE status='packed'),
        COUNT(*) FILTER(WHERE status='error'), COUNT(*) FILTER(`+where+`) FROM manga`, args...).
		Scan(&stats.Total, &stats.Pending, &stats.Organized, &stats.Packed, &stats.Error, &page.Total)
	if err != nil {
		return nil, unsupported
	}
	page.Page = min(number, max(1, (page.Total+page.PageSize-1)/page.PageSize))
	createdAt := "''"
	if hasCreatedAt {
		createdAt = "coalesce(created_at,'')"
	}
	if filter.tag == nil {
		// Put the exact GID first only for a text query.
		order = "gid = ?3 DESC, " + order
	}
	rows, err := db.Query(`SELECT gid, coalesce(token, '') <> '', title, coalesce(final_title, ''),
        coalesce(category, ''), coalesce(language, ''), status, `+createdAt+`, replace(updated_at, ' ', 'T')
        FROM manga `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, page.PageSize, (page.Page-1)*page.PageSize)...)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()
	for rows.Next() {
		var m Manga
		err := rows.Scan(&m.GID, &m.HasToken, &m.Title, &m.FinalTitle, &m.Category, &m.Language, &m.Status, &m.CreatedAt, &m.UpdatedAt)
		if err != nil {
			return nil, unsupported
		}
		m.CreatedAt = listCreatedAt(m.CreatedAt)
		page.Items = append(page.Items, m)
	}
	if err := rows.Err(); err != nil {
		return nil, unreadable
	}
	for i := range page.Items {
		if _, err := page.Items[i].readSource(db); err != nil {
			return nil, err
		}
	}
	return &page, nil
}

// A local book restored from a CBZ may still be waiting to be reconnected.
func (m *Manga) readSource(db sqliteReader) (string, error) {
	if !strings.HasPrefix(m.GID, "local:") {
		return "", nil
	}
	var folder string
	err := db.QueryRow(`SELECT coalesce(json_extract(s.value,'$.name'),''),
        coalesce(json_extract(b.value,'$.kind'),''),coalesce(json_extract(b.value,'$.metadata.folder'),'')
        FROM config b LEFT JOIN config s ON s.key=?||json_extract(b.value,'$.source_id')
        WHERE b.key=?`, localSourceKey, localBookKey+m.GID).Scan(&m.SourceName, &m.SourceKind, &folder)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return folder, err
}
