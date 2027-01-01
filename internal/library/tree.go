package library

import (
	"cmp"
	"slices"
	"strings"
)

// A nonempty GID identifies a leaf. Empty directories have neither a GID nor a status.
type TreeNode struct {
	SeriesID     int    `json:"series_id,omitempty"`
	CoverGID     string `json:"cover_gid,omitempty"`
	IsSpecial    bool   `json:"is_special,omitempty"`
	chapter      chapterKey
	membership   int
	ChapterOrder int         `json:"chapter_order,omitempty"`
	Name         string      `json:"name"`
	SearchTitles []string    `json:"search_titles,omitempty"`
	SearchTags   []string    `json:"search_tags,omitempty"`
	Status       string      `json:"status"`
	HasWarning   bool        `json:"has_warning,omitempty"`
	KeptOriginal bool        `json:"kept_original,omitempty"`
	TargetFolder string      `json:"target_folder,omitempty"`
	GID          string      `json:"gid,omitempty"`
	Ambiguous    bool        `json:"ambiguous,omitempty"`
	Children     []*TreeNode `json:"children,omitempty"`

	// Only top-level groups in a writable workspace expose archive locations.
	PackedDirs []SeriesPackedDir `json:"packed_dirs,omitempty"`
}

func (n *TreeNode) add(child *TreeNode) {
	n.Children = append(n.Children, child)
	if statusPriority(child.Status) > statusPriority(n.Status) {
		n.Status = child.Status
	}
}

func statusPriority(status string) int {
	switch status {
	case "error":
		return 4
	case "pending":
		return 3
	case "organized":
		return 2
	case "packed":
		return 1
	}
	return 0
}

// The old tree falls back to tag names only if the saved folder is empty.
func authorFolder(tags []Tag) string {
	var artists, cosplayers []string
	var group string
	for _, t := range tags {
		switch t.Namespace {
		case "artist":
			artists = append(artists, t.Name)
		case "cosplayer":
			cosplayers = append(cosplayers, t.Name)
		case "group":
			if group == "" {
				group = t.Name
			}
		}
	}
	if len(artists) == 1 {
		return artists[0]
	}
	if len(artists) == 0 && len(cosplayers) == 1 {
		return cosplayers[0]
	}
	if group != "" {
		return group
	}
	if len(artists) > 1 || len(cosplayers) > 1 {
		return "多作者"
	}
	return "_unknown"
}

type treeTags struct {
	authors []Tag
	names   []string
}

func readTreeTags(db sqliteReader) (map[string]treeTags, error) {
	rows, err := db.Query(`SELECT t.manga_gid,d.namespace,d.name,coalesce(d.display_name,'')
       FROM tags t JOIN tag_definitions d ON d.id=t.tag_def_id ORDER BY t.id`)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()
	tags := make(map[string]treeTags)
	for rows.Next() {
		var gid string
		var tag Tag
		if err := rows.Scan(&gid, &tag.Namespace, &tag.Name, &tag.DisplayName); err != nil {
			return nil, unsupported
		}
		entry := tags[gid]
		if slices.Contains(folderNamespaces, tag.Namespace) {
			entry.authors = append(entry.authors, tag)
		}
		for _, value := range []string{tag.Name, tag.DisplayName} {
			if name := tagSearchText(value); name != "" && !slices.Contains(entry.names, name) {
				entry.names = append(entry.names, name)
			}
		}
		tags[gid] = entry
	}
	if rows.Err() != nil {
		return nil, unreadable
	}
	return tags, nil
}

func (s *Service) Tree() ([]*TreeNode, error) {
	return readSnapshot(s, func(db sqliteReader) ([]*TreeNode, error) {
		return readTree(db, s.identity != nil, s.current.Kavita)
	})
}

func readTree(db sqliteReader, writable bool, currentRoot string) ([]*TreeNode, error) {
	tags, err := readTreeTags(db)
	if err != nil {
		return nil, err
	}
	memberships, fallback, err := readTreeSeries(db)
	if err != nil {
		return nil, err
	}
	registration, args := packedColumns(writable)
	rows, err := db.Query(`SELECT gid,title,coalesce(title_japanese,''),coalesce(final_title,''),coalesce(sub_title,''),
        status='pending',list_status,has_warning,kept_original,coalesce(target_folder,''), `+chapterColumns(db)+`,`+registration+`
        FROM `+organizerRows(db)+` m ORDER BY rowid`, args...)
	if err != nil {
		return nil, unsupported
	}
	defer rows.Close()

	pending := &TreeNode{Name: "待整理"}
	folders := map[string]*TreeNode{}
	folderFor := func(name string) *TreeNode {
		if folders[name] == nil {
			folders[name] = &TreeNode{Name: name}
		}
		return folders[name]
	}
	type seriesKey struct {
		folder string
		id     int
	}
	series := map[seriesKey]*TreeNode{}
	seenDirs := make(map[[2]string]bool)
	hidden := make(map[int][]*TreeNode)
	for rows.Next() {
		var node TreeNode
		var title, japanese, final, subtitle, folder, recovered, packed, root string
		var special, isPending bool
		if err := rows.Scan(&node.GID, &title, &japanese, &final, &subtitle, &isPending, &node.Status,
			&node.HasWarning, &node.KeptOriginal, &folder, &special, &recovered, &packed, &root); err != nil {
			return nil, unsupported
		}
		node.Name = cmp.Or(final, title)
		// The displayed directory may be inferred from tags, or be 待整理.
		// Repacking needs the actual saved destination.
		node.TargetFolder = folder
		node.SearchTags = tags[node.GID].names
		// Series labels can replace the display name, so collect other titles after formatting each leaf.
		addLeaf := func(parent, leaf *TreeNode) {
			// Pending and ungrouped books stay outside the series branches,
			// but can still be the first book in a read-only series preview.
			if parent.SeriesID == 0 {
				for _, member := range memberships[node.GID] {
					book := member.leaf(node, subtitle, recovered, special)
					hidden[member.id] = append(hidden[member.id], book)
				}
			}
			for _, value := range []string{title, japanese, final, subtitle} {
				if value != "" && value != leaf.Name && !slices.Contains(leaf.SearchTitles, value) {
					leaf.SearchTitles = append(leaf.SearchTitles, value)
				}
			}
			parent.add(leaf)
		}
		// An automatic error changes the badge, not directory membership.
		if isPending {
			addLeaf(pending, &node)
			continue
		}
		authors := tags[node.GID].authors
		node.Ambiguous = len(authors) > 1 && folder != "" && folder != "_unknown" && folder != "多作者"
		if folder == "" {
			folder = authorFolder(authors)
		}
		dir := folderFor(folder)
		if folder != "_unknown" && packed != "" {
			path := packedDir(cmp.Or(root, currentRoot), packed, packedGroup)
			key := [2]string{folder, path}
			if path != "" && !seenDirs[key] {
				seenDirs[key] = true
				dir.PackedDirs = append(dir.PackedDirs, SeriesPackedDir{GID: node.GID, Path: path})
			}
		}
		if folder == "_unknown" || len(memberships[node.GID]) == 0 {
			addLeaf(dir, &node)
			continue
		}
		for _, member := range memberships[node.GID] {
			key := seriesKey{folder, member.id}
			if series[key] == nil {
				series[key] = &TreeNode{Name: member.name, SeriesID: member.id}
			}
			addLeaf(series[key], member.leaf(node, subtitle, recovered, special))
		}
	}
	if rows.Err() != nil {
		return nil, unreadable
	}
	for key, dir := range series {
		delete(fallback, key.id)
		folders[key.folder].add(dir)
	}
	// Keep an entry for empty series and those with only pending or ungrouped members.
	// Leave the books in their own folders so directory actions never include them here.
	for _, saved := range fallback {
		folderFor(saved.folder).add(&TreeNode{SeriesID: saved.id, Name: saved.name})
	}

	result := []*TreeNode{pending}
	for _, name := range []string{"_unknown", "多作者"} {
		if f := folders[name]; f != nil {
			result = append(result, f)
			delete(folders, name)
		}
	}
	start := len(result)
	for _, dir := range folders {
		result = append(result, dir)
	}
	slices.SortFunc(result[start:], func(a, b *TreeNode) int { return cmp.Compare(a.Name, b.Name) })
	for _, dir := range result {
		slices.SortStableFunc(dir.Children, func(a, b *TreeNode) int {
			if (a.GID == "") != (b.GID == "") {
				if a.GID == "" {
					return -1
				}
				return 1
			}
			return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.SeriesID, b.SeriesID))
		})
	}
	setSeriesCovers(result, hidden)
	return result, nil
}

// Include members outside the visible branches when assigning Kavita issue
// numbers. Ties follow the visible tree, then stored membership order.
func setSeriesCovers(folders []*TreeNode, hidden map[int][]*TreeNode) {
	branches := make(map[int][]*TreeNode)
	for _, folder := range folders {
		for _, branch := range folder.Children {
			if id := branch.SeriesID; id != 0 {
				branches[id] = append(branches[id], branch)
			}
		}
	}
	compare := func(a, b *TreeNode) int { return cmp.Compare(a.ChapterOrder, b.ChapterOrder) }
	for id, group := range branches {
		var books []*TreeNode
		for _, branch := range group {
			books = append(books, branch.Children...)
		}
		slices.SortFunc(hidden[id], func(a, b *TreeNode) int { return cmp.Compare(a.membership, b.membership) })
		books = append(books, hidden[id]...)
		if len(books) == 0 {
			continue
		}
		keys := make([]chapterKey, len(books))
		for i, book := range books {
			keys[i] = book.chapter
		}
		for i, rank := range chapterRanks(keys) {
			books[i].ChapterOrder = rank
		}
		first := slices.MinFunc(books, compare)
		for _, branch := range group {
			slices.SortStableFunc(branch.Children, compare)
			branch.CoverGID = first.GID
		}
	}
}
