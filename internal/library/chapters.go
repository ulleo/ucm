package library

import (
	"cmp"
	"math"
	"strconv"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
)

type seriesEntry struct {
	id           int
	name, folder string
	chapter      *string
	rank         int
}

// Group by member so that historical series spanning folders appear once per actual folder.
func readTreeSeries(db sqliteReader) (map[string][]seriesEntry, map[int]seriesEntry, error) {
	// Match readSeries for equal chapters outside the visible branches. Older
	// read-only databases can lack sort_order, so keep their insertion order.
	order := "ms.rowid"
	var sorted bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('manga_series') WHERE lower(name)='sort_order')").Scan(&sorted); err != nil {
		return nil, nil, unreadable
	}
	if sorted {
		order = "ms.sort_order,ms.rowid"
	}
	rows, err := db.Query(`SELECT s.id,s.name,coalesce(s.target_folder,''),ms.manga_gid,ms.chapter
        FROM series s LEFT JOIN manga_series ms ON s.id=ms.series_id ORDER BY s.id,` + order)
	if err != nil {
		return nil, nil, unsupported
	}
	defer rows.Close()
	members := make(map[string][]seriesEntry)
	fallback := make(map[int]seriesEntry)
	for rank := 1; rows.Next(); rank++ {
		var gid *string
		var entry seriesEntry
		if err := rows.Scan(&entry.id, &entry.name, &entry.folder, &gid, &entry.chapter); err != nil {
			return nil, nil, unsupported
		}
		if gid != nil {
			entry.rank = rank
			members[*gid] = append(members[*gid], entry)
		}
		if entry.folder != "" {
			fallback[entry.id] = entry
		}
	}
	if rows.Err() != nil {
		return nil, nil, unreadable
	}
	return members, fallback, nil
}

// Minimal read-only libraries can lack config.
func hasConfigColumns(db sqliteReader) bool {
	const hasConfig = "SELECT count(*)=2 FROM pragma_table_info('config') WHERE lower(name) IN ('key','value')"
	var config bool
	return db.QueryRow(hasConfig).Scan(&config) == nil && config
}

// Fetch recovery hints only for specials whose subtitle was cleared.
func chapterColumns(db sqliteReader) string {
	special := specialColumn(db)
	if special == "0" || !hasConfigColumns(db) {
		return special + ",''"
	}
	return special + `,CASE WHEN is_special AND coalesce(m.sub_title,'')='' THEN
        coalesce((SELECT value FROM config WHERE key='` + cbz.RecoveredSubtitleKey("") + `'||m.gid),'')
        ELSE '' END`
}

func memberChapterKey(series, chapter string, special bool, title, subtitle, recovered string) chapterKey {
	if !special {
		return newChapterKey(chapter, false, title)
	}
	if subtitle == "" && recovered != "" {
		title = cbz.SpecialTitle(series, cbz.ChapterLabel(chapter, true), title, recovered)
	}
	return newChapterKey(chapter, true, cmp.Or(subtitle, title))
}

func (e seriesEntry) leaf(node TreeNode, subtitle, recovered string, special bool) *TreeNode {
	node.IsSpecial = special
	node.membership = e.rank
	chapter := ""
	if e.chapter != nil {
		chapter = *e.chapter
	}
	node.chapter = memberChapterKey(e.name, chapter, special, cmp.Or(node.Name, node.GID), subtitle, recovered)
	if special {
		node.Name = cmp.Or(subtitle, node.Name)
	}
	// Legacy libraries use both NULL and an empty string for unnumbered chapters.
	if chapter == "" {
		return &node
	}
	num, err := strconv.ParseFloat(strings.TrimSpace(chapter), 64)
	integer := err == nil && !math.IsInf(num, 0) && math.Trunc(num) == num
	if special {
		if label := cbz.ChapterLabel(chapter, true); label != "" {
			node.Name = strings.TrimSpace(label + " " + node.Name)
		}
	} else {
		if integer && strings.Contains(chapter, ".") {
			chapter = strconv.FormatFloat(num, 'f', 0, 64)
		}
		node.Name = "Ch." + chapter
		if subtitle != "" {
			node.Name += " " + subtitle
		}
	}
	return &node
}
