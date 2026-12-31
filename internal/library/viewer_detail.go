package library

import (
	"archive/zip"
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/safepath"
)

type ShelfMetadata struct {
	Subtitle string   `json:"subtitle"`
	Group    string   `json:"group"`
	Tags     []string `json:"tags"`
	Authors  []string `json:"authors"`
	Series   []string `json:"series"`
	Cover    string   `json:"cover"`
	*ShelfBookDetails
}

type ShelfBookDetails struct {
	Language   string          `json:"language"`
	Category   string          `json:"category"`
	Notes      string          `json:"notes,omitempty"`
	TagDetails []ShelfTag      `json:"tagDetails"`
	TagGroups  []ShelfTagGroup `json:"tagGroups"`
}

// Indexes refer to the same member's TagDetails in association order, starting at zero.
type ShelfTagGroup struct {
	Namespace string `json:"namespace"`
	Indexes   []int  `json:"indexes"`
}

func shelfTagGroups(tags []ShelfTag) []ShelfTagGroup {
	order := []string{"artist", "group", "cosplayer", "language", "character", "parody", "male", "female", "other", "tag"}
	indexes := make(map[string][]int, len(order))
	for _, ns := range order {
		indexes[ns] = nil
	}
	for i, tag := range tags {
		ns := tag.Namespace
		if _, known := indexes[ns]; !known {
			order = append(order, ns)
		}
		indexes[ns] = append(indexes[ns], i)
	}
	groups := make([]ShelfTagGroup, 0, min(len(tags), len(indexes)))
	for _, ns := range order {
		if ids := indexes[ns]; len(ids) > 0 {
			groups = append(groups, ShelfTagGroup{Namespace: ns, Indexes: ids})
		}
	}
	return groups
}

type ShelfTag struct {
	ShelfTagKey
	DisplayName string `json:"displayName"`
	Icon        string `json:"icon,omitempty"`
}

func (s viewerScope) pathID(rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	if s.root == "" || !strings.EqualFold(filepath.Ext(rel), ".cbz") || strings.ContainsAny(rel, ":\x00") {
		return ""
	}
	if _, err := filepath.Localize(rel); err != nil {
		return ""
	}
	return viewerDigest([]byte(s.secret + "\x00" + rel))
}

func (b *shelfBook) setReadingStatus(scope viewerScope) {
	b.PathID = scope.pathID(b.rel)
	switch {
	case scope.ReadOnly:
		b.Reason = "当前工作库为只读模式。"
	case scope.root == "":
		b.Reason = "请在电脑确认目标书库。"
	case b.Status != "packed":
		b.Reason = "未入库，请先在电脑入库。"
	case b.PathID == "":
		b.Reason = "入库登记与当前目标不符。"
	default:
		b.Readable = true
	}
}

type viewerEdition struct {
	book cbz.Book
	path archivePath
}

// Index metadata is a hint only. Detail and opening require a fresh check of
// the exact current registration, including reservations pending review.
func loadEdition(db sqliteReader, scope viewerScope, gid, pathID string) (viewerEdition, error) {
	var edition viewerEdition
	book, err := cbz.Load(db, gid)
	if err != nil {
		return edition, err
	}
	root, err := archiveRoot(db, gid)
	if err != nil {
		return edition, err
	}
	rel := book.PackedPath
	if scope.root == "" || root != scope.root || pathID == "" || scope.pathID(rel) != pathID || book.Status != "packed" || !book.MatchesPath(rel) {
		return edition, nil
	}
	dest := filepath.Join(root, strings.ReplaceAll(rel, "\\", "/"))
	blocked, err := reviewPending(db, dest)
	if err != nil || blocked {
		return edition, err
	}
	return viewerEdition{book: book, path: archivePath{dest: dest, rel: rel}}, nil
}

func (e *viewerEdition) open(scope viewerScope) (*os.File, *zip.Reader, *viewerError) {
	if e.path.dest == "" {
		return nil, nil, unavailableBook
	}
	physical, err := safepath.Physical(e.path.dest)
	if err != nil || physical != e.path.dest {
		return nil, nil, unavailableBook
	}
	e.path.info, err = os.Lstat(physical)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, &viewerError{403, "unavailable", "登记包缺失，请在电脑检查书库。"}
	}
	if err != nil {
		return nil, nil, retryViewer
	}
	if !e.path.info.Mode().IsRegular() {
		return nil, nil, unavailableBook
	}
	rel := strings.ReplaceAll(e.path.rel, "\\", "/")
	f, err := os.OpenInRoot(scope.root, filepath.FromSlash(rel))
	if err != nil {
		return nil, nil, retryViewer
	}
	z, err := e.path.archiveReader(f)
	if err != nil || len(z.File) > 50000 || e.book.CheckMetadata(z) != nil || !slices.ContainsFunc(z.File, local.ArchiveImage) || !e.path.unchanged() {
		f.Close()
		return nil, nil, unavailableBook
	}
	return f, z, nil
}

type viewerSelection struct {
	card     ShelfCard
	editions map[string]viewerEdition
}

// Resolve optional columns once per card. Minimal read-only copies can lack notes.
func viewerMetadataQuery(db sqliteReader) (string, error) {
	var language, category, notes bool
	if err := db.QueryRow(`SELECT count(*) FILTER(WHERE lower(name)='language'),
 count(*) FILTER(WHERE lower(name)='category'), count(*) FILTER(WHERE lower(name)='notes')
 FROM pragma_table_info('manga')`).Scan(&language, &category, &notes); err != nil {
		return "", err
	}
	field := func(name string, present bool) string {
		if !present {
			return "''"
		}
		return "coalesce(" + name + ",'')"
	}
	return "SELECT " + field("language", language) + "," + field("category", category) + "," + field("notes", notes) + " FROM manga WHERE gid=?", nil
}

func (b shelfBook) metadata(db sqliteReader, tags bool, query string, fields shelfFields) (*ShelfMetadata, error) {
	meta := &ShelfMetadata{Subtitle: b.subtitle, Cover: b.BookID, Group: groupFor(b.folder, b.Status == "pending").Name, Tags: []string{}, Authors: []string{}, Series: []string{}}
	for _, link := range b.membership {
		meta.Series = append(meta.Series, link.name)
	}
	if fields == shelfFull || fields == shelfIndex {
		meta.ShelfBookDetails = &ShelfBookDetails{TagDetails: []ShelfTag{}, TagGroups: []ShelfTagGroup{}}
	}
	if query != "" {
		if err := db.QueryRow(query, b.BookID).Scan(&meta.Language, &meta.Category, &meta.Notes); err != nil {
			return nil, err
		}
	}
	if !tags {
		return meta, nil
	}
	rows, err := db.Query(`SELECT d.namespace,d.name,coalesce(d.display_name,'') FROM tags t
 JOIN tag_definitions d ON d.id=t.tag_def_id WHERE t.manga_gid=? ORDER BY t.id`, b.BookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tag ShelfTag
		if err := rows.Scan(&tag.Namespace, &tag.Name, &tag.DisplayName); err != nil {
			return nil, err
		}
		if meta.ShelfBookDetails != nil {
			tag = tag.cleaned()
			if fields == shelfIndex {
				tag.Icon = ""
			}
			meta.TagDetails = append(meta.TagDetails, tag)
		}
		name := cmp.Or(tag.DisplayName, tag.Name)
		meta.Tags = append(meta.Tags, name)
		if slices.Contains(folderNamespaces, tag.Namespace) {
			meta.Authors = append(meta.Authors, name)
		}
	}
	if meta.ShelfBookDetails != nil && len(meta.TagDetails) > 0 {
		meta.TagGroups = shelfTagGroups(meta.TagDetails)
	}
	return meta, rows.Err()
}

type shelfFields int

const (
	shelfRegistration shelfFields = iota
	shelfCounts
	shelfLegacy
	shelfIndex
	shelfFull
)

func (s *Shelf) selectCard(id string, fields shelfFields) (viewerSelection, *viewerError) {
	scope := s.scope
	result, err := readSnapshot(s.books, func(db sqliteReader) (viewerSelection, error) {
		var sel viewerSelection
		shelf, err := scope.readShelf(db)
		if err != nil {
			return sel, err
		}
		books := make(map[string]*shelfBook)
		shelf.books = slices.DeleteFunc(shelf.books, func(b shelfBook) bool {
			if len(b.membership) == 0 {
				return "book:"+b.BookID != id
			}
			return !slices.ContainsFunc(b.membership, func(e seriesEntry) bool { return "series:"+shelf.seriesID(e.id) == id })
		})
		for i := range shelf.books {
			books[shelf.books[i].BookID] = &shelf.books[i]
		}
		for _, card := range shelf.fold(scope).Cards {
			if card.CardID == id {
				sel.card = card
				break
			}
		}
		// Only explicit metadata requests may include notes. Counts reuse
		// the card and pack checks without sending metadata or tag images.
		var query string
		if fields == shelfFull {
			query, err = viewerMetadataQuery(db)
			if err != nil {
				return sel, err
			}
		}
		sel.editions = map[string]viewerEdition{}
		for i := range sel.card.Members {
			m := &sel.card.Members[i]
			if fields == shelfFull || fields == shelfIndex || fields == shelfLegacy {
				m.ShelfMetadata, err = books[m.BookID].metadata(db, shelf.hasTags, query, fields)
				if err != nil {
					return sel, err
				}
			}
			if m.Readable {
				edition, err := loadEdition(db, scope, m.BookID, m.PathID)
				if err != nil {
					return sel, err
				}
				sel.editions[m.BookID] = edition
			}
		}
		return sel, nil
	})
	if err != nil {
		return result, retryViewer
	}
	if result.card.CardID == "" {
		return result, goneViewer
	}
	return result, nil
}

func (v *Viewer) replacingCard(card ShelfCard) bool {
	if v == nil {
		return false
	}
	gid := v.replacing.Load()
	return gid != nil && slices.ContainsFunc(card.Members, func(m ShelfMember) bool { return m.BookID == *gid })
}

func (s *Shelf) detail(cardID string, fields shelfFields, publisher *Viewer) (*ShelfCard, *viewerError) {
	sel, problem := s.selectCard(cardID, fields)
	if problem != nil {
		return nil, problem
	}
	// Detail requests carry only a card ID. Never cache a missing or
	// multiply linked file observed between backup and publication.
	var before uint64
	if publisher != nil {
		before = publisher.replacements.Load()
	}
	if publisher.replacingCard(sel.card) {
		return nil, busyViewer
	}
	for i := range sel.card.Members {
		m := &sel.card.Members[i]
		if e, ok := sel.editions[m.BookID]; ok {
			f, z, problem := e.open(s.scope)
			if problem != nil {
				// An entire replacement can fit inside open().
				if problem == retryViewer || publisher != nil && before != publisher.replacements.Load() {
					return nil, retryViewer
				}
				m.Readable = false
				m.Reason = problem.Message
			} else {
				// Match the reader's page numbers without decoding images or
				// opening every archive during a catalog refresh.
				for _, entry := range z.File {
					if local.ArchiveImage(entry) {
						m.PageCount++
					}
				}
				f.Close()
			}
		}
	}
	if publisher.replacingCard(sel.card) {
		return nil, busyViewer
	}
	return &sel.card, nil
}

func (v *Viewer) detail(scope viewerScope, req viewerRequest) (any, *viewerError) {
	fields := shelfLegacy
	switch req.Operation {
	case "metadata":
		fields = shelfFull
	case "index":
		fields = shelfIndex
	case "counts":
		fields = shelfCounts
	}
	card, problem := v.shelf(scope).detail(req.CardID, fields, v)
	if problem != nil {
		return nil, problem
	}
	encoded, _ := json.Marshal(card)
	version := viewerDigest(encoded)
	result := map[string]any{"version": version, "unchanged": version == req.Version}
	if version != req.Version {
		result["card"] = card
	}
	return result, nil
}
