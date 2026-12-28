package library

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
)

type ReadingMember struct {
	GID, Title string
}

// ReadingOrder snapshots the selected series without opening any books.
// A missing or stale membership leaves the reader in single-book mode.
func ReadingOrder(s *Service, gid string, seriesID int) ([]ReadingMember, error) {
	return readSnapshot(s, func(db sqliteReader) ([]ReadingMember, error) {
		var series, sorted, tags bool
		err := db.QueryRow(`SELECT
			(SELECT count(*) FROM sqlite_schema WHERE type='table' AND lower(name) IN ('series','manga_series'))=2,
			EXISTS(SELECT 1 FROM pragma_table_info('manga_series') WHERE lower(name)='sort_order'),
			(SELECT count(*) FROM sqlite_schema WHERE type='table' AND lower(name) IN ('tags','tag_definitions'))=2`).
			Scan(&series, &sorted, &tags)
		if err != nil || !series {
			return nil, err
		}
		// With no selected branch, use the first membership chosen by cbz.Load.
		order := ""
		if sorted {
			order = "ms.sort_order,"
		}
		var id int
		err = db.QueryRow(`SELECT s.id FROM manga_series ms JOIN series s ON s.id=ms.series_id
			JOIN manga m ON m.gid=ms.manga_gid
			WHERE ms.manga_gid=?1 AND (?2=0 OR s.id=?2) ORDER BY `+order+`ms.series_id LIMIT 1`, gid, seriesID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, unsupported
		}
		return readingMembers(db, id, order, tags)
	})
}

func readingMembers(db sqliteReader, id int, order string, tags bool) ([]ReadingMember, error) {
	rows, err := db.Query(`SELECT m.gid,coalesce(nullif(m.final_title,''),nullif(m.title,''),m.gid),
		m.rowid,m.status,coalesce(m.target_folder,''),ms.chapter,`+specialColumn(db)+`
		FROM manga_series ms JOIN manga m ON m.gid=ms.manga_gid
		WHERE ms.series_id=? ORDER BY `+order+`ms.rowid`, id)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()
	var books []readingChapter
	var authors map[string][]Tag
	for rows.Next() {
		var book readingChapter
		var entry seriesEntry
		var status string
		var special bool
		if err := rows.Scan(&book.GID, &book.Title, &book.row, &status, &book.folder, &entry.chapter, &special); err != nil {
			return nil, unsupported
		}
		book.leaf = entry.leaf(TreeNode{}, "", special)
		if status == "pending" {
			book.folder = "_unknown"
		} else if book.folder == "" {
			if tags && authors == nil {
				authors, err = readingAuthors(db, id)
				if err != nil {
					return nil, err
				}
			}
			book.folder = authorFolder(authors[book.GID])
		}
		books = append(books, book)
	}
	if rows.Err() != nil {
		return nil, unreadable
	}
	return orderChapters(books), nil
}

// Only members without a saved folder need the tree's author fallback.
func readingAuthors(db sqliteReader, id int) (map[string][]Tag, error) {
	rows, err := db.Query(`SELECT t.manga_gid,d.namespace,d.name FROM tags t
		JOIN tag_definitions d ON d.id=t.tag_def_id
		WHERE t.manga_gid IN (SELECT manga_gid FROM manga_series WHERE series_id=?) ORDER BY t.id`, id)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()
	authors := make(map[string][]Tag)
	for rows.Next() {
		var gid string
		var tag Tag
		if err := rows.Scan(&gid, &tag.Namespace, &tag.Name); err != nil {
			return nil, unsupported
		}
		if slices.Contains(folderNamespaces, tag.Namespace) {
			authors[gid] = append(authors[gid], tag)
		}
	}
	return authors, rows.Err()
}

type readingChapter struct {
	ReadingMember
	leaf   *TreeNode
	folder string
	row    int64
}

func orderChapters(books []readingChapter) []ReadingMember {
	// Reproduce tree order within visible branches. The stable sort keeps
	// pending and ungrouped members in their stored membership order.
	slices.SortStableFunc(books, func(a, b readingChapter) int {
		if a.folder == b.folder {
			if a.folder == "_unknown" {
				return 0
			}
			return cmp.Or(compareChapter(a.leaf, b.leaf), cmp.Compare(a.row, b.row))
		}
		if a.folder == "多作者" || b.folder == "_unknown" {
			return -1
		}
		if b.folder == "多作者" || a.folder == "_unknown" {
			return 1
		}
		return cmp.Compare(a.folder, b.folder)
	})
	// SeriesPanel keeps a complete branch as-is. Across branches it compares
	// normalized SP labels and uses the tree order above to break ties.
	if len(books) > 0 && (books[0].folder != books[len(books)-1].folder || books[0].folder == "_unknown") {
		slices.SortStableFunc(books, func(a, b readingChapter) int {
			return compareSeriesChapter(a.leaf, b.leaf)
		})
	}
	var members []ReadingMember
	for _, book := range books {
		members = append(members, book.ReadingMember)
	}
	return members
}
