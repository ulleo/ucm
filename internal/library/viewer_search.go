package library

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// Some libraries store a Markdown picture in the original tag name as well
// as its translation. Keep the visible text and a stable identity on the wire.
type ShelfTagKey struct {
	TagKey
	NameHash string `json:"nameHash,omitempty"`
}

func viewerTagNameHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (tag ShelfTagKey) valid() bool {
	if tag.NameHash == "" {
		return strings.TrimSpace(tag.Name) != ""
	}
	return len(tag.NameHash) == 2*sha256.Size && strings.Trim(tag.NameHash, "0123456789abcdef") == ""
}

// Resolve within the caller's snapshot. Never fall back to another tag whose
// ordinary name happens to equal the text left after removing a picture.
func (tag ShelfTagKey) resolve(db sqliteReader) (*TagKey, error) {
	if tag.NameHash == "" {
		return &tag.TagKey, nil
	}
	rows, err := db.Query("SELECT name FROM tag_definitions WHERE namespace=? AND instr(name,'![')>0", tag.Namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if hasTagPicture(name) && viewerTagNameHash(name) == tag.NameHash && viewerTagText(name) == tag.Name {
			return &TagKey{Namespace: tag.Namespace, Name: name}, nil
		}
	}
	return nil, rows.Err()
}

// Path evidence belongs to the unfiltered snapshot. Only the remote adapter
// needs it to reconcile reading history.
func (s *Shelf) list(filter ShelfFilter) (*ShelfCatalog, []shelfBook, *viewerError) {
	search := shelfSearch{
		query: strings.ToLower(strings.TrimSpace(filter.Query)),
		exact: make(map[ShelfTagKey]bookSet),
	}
	for _, key := range filter.Tags {
		if !key.valid() {
			return nil, nil, invalidRequest
		}
		if _, exists := search.exact[key]; !exists {
			search.exact[key] = make(bookSet)
		}
	}
	filtered := len(search.exact) > 0 || search.query != ""
	shelf, err := readSnapshot(s.books, func(db sqliteReader) (shelfData, error) {
		data, err := s.scope.readShelf(db)
		if err != nil || !filtered {
			return data, err
		}
		if search.query != "" {
			search.text = make(bookSet)
			if err := search.matchTitles(db); err != nil {
				return data, err
			}
		}
		if data.hasTags {
			err = search.matchTags(db)
		}
		return data, err
	})
	if err != nil {
		return nil, nil, retryViewer
	}
	result := shelf.fold(s.scope)
	if filtered {
		result.Cards = slices.DeleteFunc(result.Cards, func(card ShelfCard) bool { return !search.matches(card) })
	}
	return result, shelf.books, nil
}

type bookSet map[string]bool

func (set bookSet) includes(card ShelfCard) bool {
	return slices.ContainsFunc(card.Members, func(m ShelfMember) bool { return set[m.BookID] })
}

// Resolve each condition in the same library snapshot, then intersect at card
// level. Never discard members before folding or match across separate series.
type shelfSearch struct {
	query string
	text  bookSet
	exact map[ShelfTagKey]bookSet
}

func (search shelfSearch) matches(card ShelfCard) bool {
	if search.query != "" && !strings.Contains(strings.ToLower(card.Title), search.query) && !search.text.includes(card) {
		return false
	}
	for _, set := range search.exact {
		if !set.includes(card) {
			return false
		}
	}
	return true
}

func (search shelfSearch) matchTitles(db sqliteReader) error {
	var japanese, subtitle bool
	if err := db.QueryRow(`SELECT count(*) FILTER(WHERE lower(name)='title_japanese'),
 count(*) FILTER(WHERE lower(name)='sub_title') FROM pragma_table_info('manga')`).Scan(&japanese, &subtitle); err != nil {
		return err
	}
	// SQLite lower() handles ASCII only. Fold both sides in Go, using
	// NUL between fields so a query cannot match across two titles.
	columns := "coalesce(title,'') || char(0) || coalesce(final_title,'')"
	if japanese {
		columns += " || char(0) || coalesce(title_japanese,'')"
	}
	if subtitle {
		columns += " || char(0) || coalesce(sub_title,'')"
	}
	rows, err := db.Query("SELECT gid," + columns + " FROM manga")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, titles string
		if err := rows.Scan(&gid, &titles); err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(titles), search.query) {
			search.text[gid] = true
		}
	}
	return rows.Err()
}

// Text searches and suggestions look at the same visible strings. Only
// suggestions use the rank to trim and order the list.
func (tag ShelfTag) matchRank(query string) int {
	raw, display := strings.ToLower(viewerTagText(tag.Name)), strings.ToLower(viewerTagText(tag.DisplayName))
	switch {
	case raw == query || display == query:
		return 0
	case strings.HasPrefix(raw, query) || strings.HasPrefix(display, query):
		return 1
	case strings.Contains(raw, query) || strings.Contains(display, query):
		return 2
	default:
		return -1
	}
}

// Exact searches only look up the selected keys. Do not load all translated
// labels unless the user also supplied a text query.
func (search shelfSearch) matchTags(db sqliteReader) error {
	matched := make(map[int][]bookSet)
	for key, set := range search.exact {
		raw, err := key.resolve(db)
		if err != nil || raw == nil {
			return err
		}
		rows, err := db.Query("SELECT id FROM tag_definitions WHERE namespace=? AND name=?", raw.Namespace, raw.Name)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			matched[id] = append(matched[id], set)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if search.query != "" {
		if err := search.matchTagText(db, matched); err != nil {
			return err
		}
	}
	if len(matched) == 0 {
		return nil
	}
	// One association query for all conditions, including duplicate links
	// in older libraries. A tag can satisfy both text and exact conditions.
	ids, err := json.Marshal(slices.Collect(maps.Keys(matched)))
	if err != nil {
		return err
	}
	rows, err := db.Query("SELECT manga_gid,tag_def_id FROM tags WHERE tag_def_id IN (SELECT value FROM json_each(?))", string(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gid string
		var id int
		if err := rows.Scan(&gid, &id); err != nil {
			return err
		}
		for _, set := range matched[id] {
			set[gid] = true
		}
	}
	return rows.Err()
}

func (search shelfSearch) matchTagText(db sqliteReader, matched map[int][]bookSet) error {
	rows, err := db.Query(`SELECT id,name,coalesce(display_name,'') FROM tag_definitions
 WHERE id IN (SELECT tag_def_id FROM tags)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var tag ShelfTag
		if err := rows.Scan(&id, &tag.Name, &tag.DisplayName); err != nil {
			return err
		}
		if tag.matchRank(search.query) >= 0 {
			matched[id] = append(matched[id], search.text)
		}
	}
	return rows.Err()
}

// Only tags attached to works in this library are discoverable. Never match
// the URL, alt text or encoded pixels inside a translated label.
func (s *Shelf) tags(query string) ([]ShelfTag, *viewerError) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, invalidRequest
	}
	tags, err := readSnapshot(s.books, func(db sqliteReader) ([]ShelfTag, error) {
		var present bool
		if err := db.QueryRow("SELECT count(*)=2 FROM sqlite_schema WHERE lower(name) IN ('tags','tag_definitions')").Scan(&present); err != nil || !present {
			return []ShelfTag{}, err
		}
		rows, err := db.Query(`SELECT d.namespace,d.name,coalesce(d.display_name,'') FROM tag_definitions d
 WHERE d.id IN (SELECT t.tag_def_id FROM tags t JOIN manga m ON t.manga_gid=m.gid) ORDER BY d.id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		// Keep exact matches ahead of prefixes and substrings, with stable ties.
		var ranked [3][]ShelfTag
		// Older read-only schemas can have several definitions for the same
		// identity. Count it once and retain the best matching translation.
		best := make(map[TagKey]int)
		for rows.Next() {
			var tag ShelfTag
			if err := rows.Scan(&tag.Namespace, &tag.Name, &tag.DisplayName); err != nil {
				return nil, err
			}
			rank := tag.matchRank(query)
			if rank < 0 || len(ranked[rank]) == 24 {
				continue
			}
			if prior, ok := best[tag.TagKey]; ok && prior <= rank {
				continue
			}
			best[tag.TagKey] = rank
			ranked[rank] = append(ranked[rank], tag)
		}
		result := make([]ShelfTag, 0, 24)
		for rank, matches := range ranked {
			for _, tag := range matches {
				if best[tag.TagKey] == rank && len(result) < 24 {
					result = append(result, tag.cleaned())
				}
			}
		}
		return result, rows.Err()
	})
	if err != nil {
		return nil, retryViewer
	}
	return tags, nil
}
