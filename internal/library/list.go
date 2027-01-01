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
		field = "CASE list_status WHEN 'pending' THEN 1 WHEN 'organized' THEN 2 WHEN 'packed' THEN 3 WHEN 'error' THEN 4 END"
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

type RepackCandidate struct {
	GID          string `json:"gid"`
	Title        string `json:"title"`
	Folder       string `json:"folder"`
	Status       string `json:"status"`
	HasWarning   bool   `json:"has_warning,omitempty"`
	KeptOriginal bool   `json:"kept_original,omitempty"`
}

// Return the whole filtered list in one snapshot. Keep ungrouped rows so
// the picker can explain why they cannot be selected for packing.
func (s *Service) RepackCandidates(keyword, status, source string, tag *TagKey, order ListOrder) ([]RepackCandidate, error) {
	filter := listFilter{keyword: keyword, status: status, source: source, tag: tag, order: order}
	return readSnapshot(s, func(db sqliteReader) ([]RepackCandidate, error) {
		q, err := filter.query(db)
		if err != nil {
			return nil, err
		}
		rows, err := db.Query(`SELECT gid, coalesce(nullif(final_title,''),nullif(title,''),gid),
			coalesce(target_folder,''), list_status, has_warning, kept_original
			FROM `+q.books+" "+q.where+" ORDER BY "+q.order, q.args...)
		if err != nil {
			return nil, unsupported
		}
		defer rows.Close()
		books := []RepackCandidate{}
		for rows.Next() {
			var book RepackCandidate
			if err := rows.Scan(&book.GID, &book.Title, &book.Folder, &book.Status, &book.HasWarning, &book.KeptOriginal); err != nil {
				return nil, unsupported
			}
			books = append(books, book)
		}
		if rows.Err() != nil {
			return nil, unreadable
		}
		return books, nil
	})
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
		const where = `WHERE gid IN (
            SELECT manga_gid FROM tags WHERE tag_def_id IN (
                SELECT id FROM tag_definitions WHERE namespace = ?1 AND name = ?2))`
		return where, []any{f.tag.Namespace, f.tag.Name}, nil
	}
	// Accept a copied GID or its number without changing the literal substring query.
	gid := strings.ToLower(strings.TrimSpace(f.keyword))
	if !strings.HasPrefix(gid, "local:") && !strings.HasPrefix(gid, "ehv:") {
		gid = "ehv:" + gid
	}
	args := []any{f.keyword, gid}
	// instr treats %, _, and backslashes literally.
	match := `?1 = '' OR gid = ?2 OR instr(lower(title),lower(?1)) OR instr(lower(final_title),lower(?1))`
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
			match += ` OR gid IN (SELECT manga_gid FROM tags WHERE tag_def_id IN (SELECT value FROM json_each(?3)))`
			args = append(args, string(data))
		}
	}
	return `WHERE (` + match + `)`, args, nil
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

type listQuery struct {
	books, where, order, createdAt string
	args                           []any
}

// Pack warnings overlap the organizer's mutually exclusive statuses. Build
// the two sparse sets from the indexed key prefix, without loading messages
// or looking up config once for every book.
func organizerRows(db sqliteReader) string {
	flags := "0 AS has_warning, 0 AS kept_original"
	if hasConfigColumns(db) {
		const warnings = `SELECT substr(key, instr(key, ':') + 1) FROM config WHERE key GLOB '` + packWarningKey + `*'`
		flags = `gid IN (` + warnings + `) AS has_warning,
			gid IN (` + warnings + ` AND CASE WHEN json_valid(value) THEN json_extract(value,'$.original')=1 END) AS kept_original`
	}
	return "(SELECT rowid, *, " + organizerStatus(db) + " AS list_status, " + flags + " FROM manga)"
}

func (filter listFilter) query(db sqliteReader) (listQuery, error) {
	// Some read-only libraries have just the basic manga columns.
	var hasCreatedAt, japanese, tags bool
	err := db.QueryRow(`SELECT
        EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='created_at'),
        EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='title_japanese'),
        (SELECT count(*) FROM sqlite_schema WHERE type='table' AND lower(name) IN ('tags','tag_definitions'))=2`).
		Scan(&hasCreatedAt, &japanese, &tags)
	if err != nil {
		return listQuery{}, unsupported
	}
	order, err := filter.order.orderBy(hasCreatedAt)
	if err != nil {
		return listQuery{}, err
	}
	where, args, err := filter.where(db, japanese, tags)
	if err != nil {
		return listQuery{}, err
	}
	switch filter.status {
	case "":
	case "warning":
		where += " AND has_warning"
	case "original":
		where += " AND kept_original"
	default:
		where += " AND list_status=?"
		args = append(args, filter.status)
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
	books := organizerRows(db) + " AS manga"
	createdAt := "''"
	if hasCreatedAt {
		createdAt = "coalesce(created_at,'')"
	}
	if filter.tag == nil {
		// Put the exact GID first only for a text query.
		order = "gid = ?2 DESC, " + order
	}
	return listQuery{books: books, where: where, order: order, createdAt: createdAt, args: args}, nil
}

func queryPage(db sqliteReader, path string, number int, filter listFilter) (*Page, error) {
	if number < 1 {
		return nil, errors.New("页码必须大于零。")
	}
	q, err := filter.query(db)
	if err != nil {
		return nil, err
	}
	page := Page{Name: filepath.Base(path), Page: number, PageSize: 20, Items: []Manga{}}
	stats := &page.Stats
	err = db.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER(WHERE list_status='pending'),
        COUNT(*) FILTER(WHERE list_status='organized'), COUNT(*) FILTER(WHERE list_status='packed'),
        COUNT(*) FILTER(WHERE list_status='error'), COUNT(*) FILTER(WHERE has_warning),
        COUNT(*) FILTER(WHERE kept_original), COUNT(*) FILTER(`+q.where+`) FROM `+q.books, q.args...).
		Scan(&stats.Total, &stats.Pending, &stats.Organized, &stats.Packed, &stats.Error,
			&page.WarningCount, &page.OriginalCount, &page.Total)
	if err != nil {
		return nil, unsupported
	}
	page.Page = min(number, max(1, (page.Total+page.PageSize-1)/page.PageSize))
	rows, err := db.Query(`SELECT gid, coalesce(token, '') <> '', title, coalesce(final_title, ''),
        coalesce(category, ''), coalesce(language, ''), list_status, has_warning, kept_original,
        `+q.createdAt+`, replace(updated_at, ' ', 'T')
        FROM `+q.books+` `+q.where+` ORDER BY `+q.order+` LIMIT ? OFFSET ?`,
		append(q.args, page.PageSize, (page.Page-1)*page.PageSize)...)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()
	for rows.Next() {
		var m Manga
		err := rows.Scan(&m.GID, &m.HasToken, &m.Title, &m.FinalTitle, &m.Category, &m.Language, &m.Status,
			&m.HasWarning, &m.KeptOriginal, &m.CreatedAt, &m.UpdatedAt)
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
