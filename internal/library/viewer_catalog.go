package library

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ShelfMember struct {
	BookID    string `json:"bookId"`
	PathID    string `json:"pathId"`
	Title     string `json:"title"`
	Chapter   string `json:"chapter"`
	Special   bool   `json:"special"`
	Status    string `json:"status"`
	Readable  bool   `json:"readable"`
	Reason    string `json:"reason"`
	PageCount int    `json:"pageCount,omitempty"`
	*ShelfMetadata
}

type ShelfCard struct {
	CardID   string        `json:"cardId"`
	SeriesID string        `json:"seriesId"`
	Title    string        `json:"title"`
	Cover    string        `json:"cover"`
	GroupIDs []string      `json:"groupIds"`
	Members  []ShelfMember `json:"members"`
}

type ShelfGroup struct {
	ID   string    `json:"groupId"`
	Name string    `json:"name"`
	Kind string    `json:"kind"`
	Tag  *ShelfTag `json:"tag,omitempty"`
}

type viewerCatalog struct {
	Scan       int64           `json:"scan"`
	Removed    []viewerRemoval `json:"removed"`
	Library    ViewerLibrary   `json:"library"`
	Version    string          `json:"version"`
	SnapshotID string          `json:"snapshotId"`
	Cursor     string          `json:"cursor"`
	Unchanged  bool            `json:"unchanged"`
	ShelfCatalog
}

type shelfBook struct {
	ShelfMember
	row                         int64
	folder, subtitle, recovered string
	authors                     []Tag
	membership                  []seriesEntry
	rel                         string
}

type shelfData struct {
	hasTags   bool
	books     []shelfBook
	fallback  map[int]seriesEntry
	claims    map[string]int
	seriesIDs map[int]string
}

// SQLite may reuse the highest deleted series number. Preserve the original
// creation timestamp (including microseconds) without exposing it to devices.
func (s *shelfData) readSeriesIDs(db sqliteReader) error {
	rows, err := db.Query("SELECT id, id || ':' || created_at FROM series WHERE created_at IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	s.seriesIDs = make(map[int]string)
	for rows.Next() {
		var id int
		var identity string
		if err := rows.Scan(&id, &identity); err != nil {
			return err
		}
		s.seriesIDs[id] = viewerDigest([]byte(identity))
	}
	return rows.Err()
}

func (s shelfData) seriesID(id int) string {
	// Minimal read-only databases can lack series.created_at.
	return cmp.Or(s.seriesIDs[id], strconv.Itoa(id))
}

// Read all rows in one committed transaction. Folding, sorting and encoding
// happen only after the transaction and the desktop's read lock are released.
func (scope viewerScope) readShelf(db sqliteReader) (shelfData, error) {
	shelf := shelfData{claims: map[string]int{}}
	var created, series, seriesCreated, folder, subtitle bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='created_at'),
  (SELECT count(*) FROM sqlite_schema WHERE lower(name) IN ('series','manga_series'))=2,
  EXISTS(SELECT 1 FROM pragma_table_info('series') WHERE lower(name)='created_at'),
  (SELECT count(*) FROM sqlite_schema WHERE lower(name) IN ('tags','tag_definitions'))=2,
  EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='target_folder'),
  EXISTS(SELECT 1 FROM pragma_table_info('manga') WHERE lower(name)='sub_title')`).Scan(&created, &series, &seriesCreated, &shelf.hasTags, &folder, &subtitle); err != nil {
		return shelf, err
	}
	var links map[string][]seriesEntry
	var authors map[string]treeTags
	var err error
	if series {
		if seriesCreated {
			if err := shelf.readSeriesIDs(db); err != nil {
				return shelf, err
			}
		}
		links, shelf.fallback, err = readTreeSeries(db)
		if err != nil {
			return shelf, err
		}
	}
	if shelf.hasTags {
		authors, err = readTreeTags(db)
		if err != nil {
			return shelf, err
		}
	}
	reservation, registration := "''", "''"
	var args []any
	if scope.root != "" {
		reservation = "coalesce(packed_path,'')"
		registration = "CASE WHEN coalesce(packed_path,'')<>'' AND " + strings.ReplaceAll(rootQuery, "manga.gid", "m.gid") + "=?2 THEN packed_path ELSE '' END"
		args = []any{initialArchiveRoot, scope.root}
	}
	placement, sub, chapter := "''", "''", specialColumn(db)+",''"
	if folder {
		placement = "coalesce(target_folder,'')"
	}
	if subtitle {
		sub = "coalesce(sub_title,'')"
		chapter = chapterColumns(db)
	}
	order, _ := ListOrder{}.orderBy(created)
	rows, err := db.Query(`SELECT rowid,gid,coalesce(nullif(final_title,''),nullif(title,''),gid),
  status,`+reservation+","+placement+","+sub+","+chapter+","+registration+`
  FROM manga m ORDER BY `+order, args...)
	if err != nil {
		return shelf, err
	}
	defer rows.Close()
	for rows.Next() {
		var book shelfBook
		var reserved string
		if err := rows.Scan(&book.row, &book.BookID, &book.Title, &book.Status, &reserved, &book.folder, &book.subtitle, &book.Special, &book.recovered, &book.rel); err != nil {
			return shelf, err
		}
		// Keep all reservations, even those registered under an earlier target.
		if reserved != "" {
			shelf.claims[targetKey(reserved)]++
		}
		book.membership = links[book.BookID]
		book.authors = authors[book.BookID].authors
		if book.Status == "pending" {
			book.folder = "_unknown"
		} else if book.folder == "" {
			book.folder = authorFolder(book.authors)
		}
		shelf.books = append(shelf.books, book)
	}
	return shelf, rows.Err()
}

func groupFor(folder string, pending bool) ShelfGroup {
	switch {
	case pending:
		return ShelfGroup{ID: "pending", Name: "待整理", Kind: "pending"}
	case folder == "_unknown":
		return ShelfGroup{ID: "unknown", Name: "未分组", Kind: "unknown"}
	case folder == "多作者":
		return ShelfGroup{ID: "multiple", Name: folder, Kind: "multiple"}
	default:
		// A computed folder can be an author's original tag name.
		label := folder
		if hasTagPicture(folder) {
			label = cmp.Or(viewerTagText(folder), "未命名分组")
		}
		return ShelfGroup{ID: "folder:" + viewerDigest([]byte(folder)), Name: label, Kind: "folder"}
	}
}

// Match raw folder names before stripping pictures. A present nil entry
// means multiple identities matched and keeps later books from choosing one.
type shelfGroupTags map[string]*Tag

func (matches shelfGroupTags) add(folder string, authors []Tag) {
	for i := range authors {
		t := &authors[i]
		if strings.TrimSpace(t.Name) == "" {
			continue
		}
		if folder != t.Name && folder != t.DisplayName && folder != tagFolder(*t) {
			// Saved translations may be older than the tag dictionary.
			prefix, ok := strings.CutSuffix(folder, " ("+t.Name+")")
			if !ok || strings.TrimSpace(prefix) == "" {
				continue
			}
		}
		if prior, seen := matches[folder]; !seen {
			matches[folder] = t
		} else if prior == nil || prior.Namespace != t.Namespace || prior.Name != t.Name {
			matches[folder] = nil
			return
		}
	}
}

func (s shelfData) exclusive(rel string) bool {
	return rel != "" && s.claims[targetKey(rel)] == 1
}

func (s shelfData) fold(scope viewerScope) *ShelfCatalog {
	result := &ShelfCatalog{Cards: []ShelfCard{}, Groups: []ShelfGroup{groupFor("", true)}}
	groups := map[string]bool{}
	tags := shelfGroupTags{}
	series := map[int]int{}
	type link struct {
		book  *shelfBook
		entry seriesEntry
	}
	byCard := map[int][]link{}
	for i := range s.books {
		b := &s.books[i]
		b.setReadingStatus(scope)
		if b.rel != "" && !s.exclusive(b.rel) {
			b.Readable = false
			b.Reason = "入库登记冲突，请在电脑检查书库。"
			b.PathID = ""
		}
		if b.Status != "pending" {
			groups[b.folder] = true
			tags.add(b.folder, b.authors)
		}
		if len(b.membership) == 0 {
			result.Cards = append(result.Cards, ShelfCard{CardID: "book:" + b.BookID, Title: b.Title, GroupIDs: []string{groupFor(b.folder, b.Status == "pending").ID}, Members: []ShelfMember{b.ShelfMember}, Cover: b.BookID})
			continue
		}
		slices.SortFunc(b.membership, func(a, b seriesEntry) int { return cmp.Or(strings.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) })
		for _, entry := range b.membership {
			if b.folder != "_unknown" {
				delete(s.fallback, entry.id)
			}
			index, ok := series[entry.id]
			if !ok {
				index = len(result.Cards)
				series[entry.id] = index
				id := s.seriesID(entry.id)
				result.Cards = append(result.Cards, ShelfCard{CardID: "series:" + id, SeriesID: id, Title: entry.name})
			}
			byCard[index] = append(byCard[index], link{b, entry})
		}
	}
	for _, entry := range s.fallback {
		groups[entry.folder] = true
	}
	for _, name := range []string{"_unknown", "多作者"} {
		if groups[name] {
			result.Groups = append(result.Groups, groupFor(name, false))
			delete(groups, name)
		}
	}
	// Keep the desktop folder order even when stripping an image changes a label.
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		group := groupFor(name, false)
		if t := tags[name]; t != nil {
			tag := ShelfTag{DisplayName: t.DisplayName}
			tag.Namespace, tag.Name = t.Namespace, t.Name
			group.Tag = new(tag.cleaned())
		}
		result.Groups = append(result.Groups, group)
	}
	for i, links := range byCard {
		card := &result.Cards[i]
		slices.SortFunc(links, func(a, b link) int { return cmp.Compare(a.entry.rank, b.entry.rank) })
		var keys []chapterKey
		var books []readingChapter
		members := map[string]ShelfMember{}
		for _, l := range links {
			b := l.book
			m := b.ShelfMember
			if l.entry.chapter != nil {
				m.Chapter = *l.entry.chapter
			}
			members[b.BookID] = m
			gid := groupFor(b.folder, b.Status == "pending").ID
			if !slices.Contains(card.GroupIDs, gid) {
				card.GroupIDs = append(card.GroupIDs, gid)
			}
			keys = append(keys, memberChapterKey(card.Title, m.Chapter, m.Special, m.Title, b.subtitle, b.recovered))
			books = append(books, readingChapter{ReadingMember: ReadingMember{b.BookID, b.Title}, row: b.row, folder: b.folder})
		}
		for j, rank := range chapterRanks(keys) {
			books[j].rank = rank
		}
		for _, m := range orderChapters(books) {
			card.Members = append(card.Members, members[m.GID])
		}
		card.Cover = card.Members[0].BookID
	}
	return result
}

type viewerSnapshot struct {
	catalog *viewerCatalog
	device  string
	expires time.Time
	bytes   int
}

const catalogBatch = 256

func (s viewerSnapshot) batch(start int) *viewerCatalog {
	result := *s.catalog
	end := min(start+catalogBatch, len(result.Cards))
	if start > 0 {
		result.Removed = []viewerRemoval{}
		result.Groups = []ShelfGroup{}
	}
	if end < len(result.Cards) {
		result.Cursor = result.SnapshotID + "." + strconv.Itoa(end)
	}
	result.Cards = result.Cards[start:end]
	return &result
}

func (v *Viewer) catalog(scope viewerScope, req viewerRequest) (*viewerCatalog, *viewerError) {
	if req.Tag != nil {
		// The original quick search accepts just one tag. Combined
		// searches always use the array, even with a single selected tag.
		if req.Tags != nil || strings.TrimSpace(req.Query) != "" {
			return nil, invalidRequest
		}
		req.Tags = []ShelfTagKey{*req.Tag}
	}
	if req.Cursor != "" {
		id, offset, _ := strings.Cut(req.Cursor, ".")
		start, err := strconv.Atoi(offset)
		if err != nil || start <= 0 || start%catalogBatch != 0 {
			return nil, expiredViewer
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, s := range v.snapshots {
			c := s.catalog
			if c.SnapshotID == id && s.device == req.device && c.Library == scope.ViewerLibrary && time.Now().Before(s.expires) && start < len(c.Cards) {
				return s.batch(start), nil
			}
		}
		return nil, expiredViewer
	}
	index, books, problem := v.shelf(scope).list(ShelfFilter{Query: req.Query, Tags: req.Tags})
	if problem != nil {
		return nil, problem
	}
	result := &viewerCatalog{Library: scope.ViewerLibrary, ShelfCatalog: *index}
	v.mu.Lock()
	if err := v.rememberPathsLocked(scope, books); err != nil {
		v.mu.Unlock()
		return nil, retryViewer
	}
	result.Scan, result.Removed = v.cleanups(scope, req.Scan)
	v.mu.Unlock()
	encoded, _ := json.Marshal([]any{result.Groups, result.Cards})
	result.Version = viewerDigest(encoded)
	if result.Version == req.Version {
		result.Unchanged = true
		result.Groups = []ShelfGroup{}
		result.Cards = []ShelfCard{}
		return result, nil
	}
	result.SnapshotID = rand.Text()
	snap := viewerSnapshot{result, req.device, time.Now().Add(2 * time.Minute), len(encoded)}
	if len(result.Cards) > catalogBatch {
		v.mu.Lock()
		defer v.mu.Unlock()
		if scope != v.current {
			return nil, changedLibrary
		}
		const capacity = 64 << 20
		if snap.bytes > capacity {
			return nil, retryViewer
		}
		keep := []viewerSnapshot{snap}
		used := snap.bytes
		for _, old := range v.snapshots {
			if len(keep) < 8 && used+old.bytes <= capacity && time.Now().Before(old.expires) {
				keep = append(keep, old)
				used += old.bytes
			}
		}
		v.snapshots = keep
	}
	return snap.batch(0), nil
}
