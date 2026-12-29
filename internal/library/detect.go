package library

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ulleo/ucm/internal/local"
)

type SeriesPreview struct {
	Token   string           `json:"token"`
	Groups  []DetectedGroup  `json:"groups"`
	Singles []DetectedMember `json:"singles"`
	Skipped []DetectedMember `json:"skipped"`
}

type SeriesCandidate struct {
	identity string
	ID       int    `json:"id"`
	Name     string `json:"name"`
}

type DetectedGroup struct {
	Candidates   []SeriesCandidate `json:"candidates"`
	Name         string            `json:"name"`
	TargetFolder string            `json:"target_folder"`
	Members      []DetectedMember  `json:"members"`
}

type DetectedMember struct {
	seriesName   string
	subtitle     string
	ChapterOrder int    `json:"chapter_order,omitempty"`
	GID          string `json:"gid"`
	Title        string `json:"title"`
	Chapter      string `json:"chapter"`
	IsSpecial    bool   `json:"is_special,omitempty"`
}

func (s *Service) DetectSeries(gids []string) (*SeriesPreview, error) {
	preview, err := readSnapshot(s, func(db sqliteReader) (*SeriesPreview, error) {
		return detectSeries(db, s.path, gids)
	})
	if err != nil {
		return nil, err
	}
	// Rank only for display, after the preview token has been created.
	// The selection order still determines the saved membership order.
	for _, group := range preview.Groups {
		keys := make([]chapterKey, len(group.Members))
		for i, book := range group.Members {
			keys[i] = memberChapterKey(group.Name, book.Chapter, book.IsSpecial, cmp.Or(book.Title, book.GID), book.subtitle, "")
		}
		for i, rank := range chapterRanks(keys) {
			group.Members[i].ChapterOrder = rank
		}
	}
	return preview, nil
}

func detectSeries(db sqliteReader, path string, gids []string) (*SeriesPreview, error) {
	ids, err := json.Marshal(gids)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT m.gid,coalesce(nullif(m.final_title,''),m.title),coalesce(m.sub_title,''),m.target_folder,
    EXISTS(SELECT 1 FROM manga_series WHERE manga_gid=m.gid), coalesce(r.value,'')
    FROM json_each(?) j JOIN manga m ON m.gid=j.value
    LEFT JOIN config r ON m.gid GLOB 'local:*' AND r.key=?||m.gid
    GROUP BY m.gid ORDER BY min(j.key)`, string(ids), localBookKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type directory struct{ books, skipped []DetectedMember }
	var folders, memberFolders []sql.NullString
	dirs := make(map[sql.NullString]*directory)
	preview := &SeriesPreview{Groups: []DetectedGroup{}, Singles: []DetectedMember{}, Skipped: []DetectedMember{}}
	for rows.Next() {
		var book DetectedMember
		var folder sql.NullString
		var linked bool
		var raw string
		if err := rows.Scan(&book.GID, &book.Title, &book.subtitle, &folder, &linked, &raw); err != nil {
			return nil, err
		}
		memberFolders = append(memberFolders, folder)
		if dirs[folder] == nil {
			folders = append(folders, folder)
			dirs[folder] = &directory{}
		}
		dir := dirs[folder]
		if linked {
			dir.skipped = append(dir.skipped, book)
		} else {
			if strings.HasPrefix(book.GID, "local:") {
				var record local.Record
				if raw != "" {
					if err := json.Unmarshal([]byte(raw), &record); err != nil {
						return nil, err
					}
				}
				book.detectLocal(record)
			} else {
				book.seriesName, book.Chapter = detectChapter(book.Title)
			}
			dir.books = append(dir.books, book)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	candidates, err := seriesCandidates(db)
	if err != nil {
		return nil, err
	}
	for _, folder := range folders {
		dir := dirs[folder]
		preview.Skipped = append(preview.Skipped, dir.skipped...)
		preview.addFolder(folder.String, dir.books, candidates[folder])
	}
	// SQLite can reuse an ID after deletion. Bind each matching candidate's
	// creation time and membership, but ignore changes to unrelated series.
	identities := map[int]string{}
	for _, group := range preview.Groups {
		for _, candidate := range group.Candidates {
			identities[candidate.ID] = candidate.identity
		}
	}
	snapshot, err := json.Marshal([]any{path, gids, preview, memberFolders, identities})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(snapshot)
	preview.Token = hex.EncodeToString(digest[:])
	return preview, nil
}

func seriesCandidates(db sqliteReader) (map[sql.NullString][]SeriesCandidate, error) {
	rows, err := db.Query(`WITH scope AS (` + seriesScopes + `),
        scoped AS (SELECT folder,id,name,created_at FROM scope GROUP BY id HAVING count(*)=1)
        SELECT folder,id,name,json_array(created_at,json_group_array(ms.manga_gid ORDER BY ms.manga_gid))
        FROM scoped LEFT JOIN manga_series ms ON ms.series_id=scoped.id GROUP BY id ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[sql.NullString][]SeriesCandidate)
	for rows.Next() {
		var folder sql.NullString
		var candidate SeriesCandidate
		if err := rows.Scan(&folder, &candidate.ID, &candidate.Name, &candidate.identity); err != nil {
			return nil, err
		}
		result[folder] = append(result[folder], candidate)
	}
	return result, rows.Err()
}

func (p *SeriesPreview) addFolder(folder string, books []DetectedMember, existing []SeriesCandidate) {
	var names []string
	groups := make(map[string][]DetectedMember)
	hasLocal := make(map[string]bool)
	for _, book := range books {
		name := book.seriesName
		if name == "" {
			p.Singles = append(p.Singles, book)
			continue
		}
		if _, ok := groups[name]; !ok {
			names = append(names, name)
		}
		groups[name] = append(groups[name], book)
		if strings.HasPrefix(book.GID, "local:") {
			hasLocal[name] = true
		}
	}
	// Legacy title guesses can merge by prefix. Keep local suggestions
	// distinct, in particular a volume containing individually stored chapters.
	var multi []string
	for _, name := range names {
		if len(groups[name]) > 1 {
			multi = append(multi, name)
		}
	}
	for _, name := range names {
		if len(groups[name]) != 1 || hasLocal[name] {
			continue
		}
		for _, other := range multi {
			if hasLocal[other] && distinctVolumes(name, other) {
				continue
			}
			if sameEdition(name, other) {
				groups[other] = append(groups[other], groups[name]...)
				delete(groups, name)
				break
			}
		}
	}
	for _, name := range names {
		members := groups[name]
		if len(members) == 0 {
			continue
		}
		key := seriesKey(name)
		matches := []SeriesCandidate{}
		for _, candidate := range existing {
			other := seriesKey(candidate.Name)
			if hasLocal[name] && distinctVolumes(name, candidate.Name) {
				continue
			}
			if strings.HasPrefix(other, key) || strings.HasPrefix(key, other) {
				matches = append(matches, candidate)
			}
		}
		if len(members) == 1 && len(matches) == 0 && (!hasLocal[name] || members[0].Chapter == "") {
			p.Singles = append(p.Singles, members[0])
		} else {
			p.Groups = append(p.Groups, DetectedGroup{Name: name, TargetFolder: folder, Members: members, Candidates: matches})
		}
	}
}

func distinctVolumes(a, b string) bool {
	return (localVolume.MatchString(a) || localVolume.MatchString(b)) && seriesKey(a) != seriesKey(b)
}

type SeriesChoice struct {
	ExistingID int    `json:"existing_id"`
	NewName    string `json:"new_name"`
}

type AppliedSeries struct {
	Created int `json:"created"`
	Linked  int `json:"linked"`
}

// Only the user's decisions cross back from the preview. Derive membership,
// chapters and sort order again in the same immediate transaction as the links.
func (s *Service) ApplyDetectedSeries(gids []string, token string, choices []SeriesChoice) (AppliedSeries, error) {
	var result AppliedSeries
	err := Write(s, func(tx *sql.Tx, p Paths) error {
		preview, err := detectSeries(tx, p.Database, gids)
		if err != nil {
			return err
		}
		if preview.Token != token || len(choices) != len(preview.Groups) {
			return errors.New("系列预览已失效，请重新识别。")
		}
		for i, group := range preview.Groups {
			choice := choices[i]
			id := choice.ExistingID
			if id == 0 {
				name := strings.TrimSpace(choice.NewName)
				if name == "" || utf8.RuneCountInString(name) > 256 {
					return errors.New("系列名称须为 1–256 个字符。")
				}
				if len(group.Candidates) > 1 && name == group.Name {
					return errors.New("同目录匹配到多个系列，请选择具体系列或改名新建。")
				}
				id, err = createSeries(tx, NewSeries{Name: name, TargetFolder: group.TargetFolder})
				if err != nil {
					return err
				}
				result.Created++
			} else if choice.NewName != "" || !slices.ContainsFunc(group.Candidates, func(c SeriesCandidate) bool { return c.ID == id }) {
				return errors.New("请选择同目录的候选系列。")
			}
			for order, member := range group.Members {
				if err := linkSeriesMember(tx, id, member.GID, &member.Chapter, order); err != nil {
					return err
				}
				if member.IsSpecial {
					if _, err := tx.Exec("UPDATE manga SET is_special=1,updated_at=? WHERE gid=?", timestamp(), member.GID); err != nil {
						return err
					}
				}
				result.Linked++
			}
		}
		return nil
	})
	if err != nil {
		return AppliedSeries{}, err
	}
	return result, nil
}
