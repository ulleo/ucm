package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
)

type gallery struct {
	title                     string
	japanese, language, token sql.NullString
	category                  string
	categoryID                int
	keepToken, keepCategory   bool
	tags                      []TagKey
	copies                    int
}

var exportCategories = map[int64]string{1: "Doujinshi", 2: "Manga", 3: "Artist CG", 4: "Game CG", 5: "Western", 6: "Non-H", 7: "Image Set", 8: "Cosplay", 9: "Asian Porn", 10: "Misc"}
var exportFields = []string{"title", "titlejpn", "token", "simplelanguage", "category"}
var exportTagFields = []string{"artist", "cosplayer", "character", "group", "language", "parody", "female", "male", "misc", "mixed", "other"}

// A missing timestamped export is normal. An existing but unreadable export
// must fail the scan before any work is committed, including removals.
func loadExport(path string) (map[string]*gallery, error) {
	if _, err := os.Stat(path); path == "" || os.IsNotExist(err) {
		return nil, nil
	}
	data, err := readExport(context.Background(), path)
	if err != nil {
		return nil, errors.New("无法读取 EhViewer 导出库，请检查文件权限、格式和完整性。")
	}
	return data, nil
}

// DOWNLOADS alone defines membership. Optional GALLERIES fields supply
// defaults for missing/NULL values, just as in the phone's EhDatabase reader.
func readExport(ctx context.Context, path string) (map[string]*gallery, error) {
	db, err := openImmutable(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var check string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check); err != nil {
		return nil, err
	}
	if check != "ok" {
		return nil, ErrEHExportInvalid
	}
	type record struct {
		fields exportRow
		copies int
	}
	records := make(map[string]record)
	err = exportRows(ctx, db, "downloads", exportFields, func(gid string, fields exportRow) {
		records[gid] = record{fields, records[gid].copies + 1}
	})
	if err != nil {
		return nil, err
	}
	galleries := make(map[string]exportRow)
	err = exportRows(ctx, db, "galleries", exportFields, func(gid string, fields exportRow) {
		if _, ok := records[gid]; ok {
			galleries[gid] = fields
		}
	})
	if err != nil {
		return nil, err
	}
	data := make(map[string]*gallery, len(records))
	for gid, r := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		get := func(name string) sql.NullString {
			if v := r.fields[name]; v.Valid {
				return v
			}
			return galleries[gid][name]
		}
		omitted := func(name string) bool {
			_, download := r.fields[name]
			_, gallery := galleries[gid][name]
			return !download && !gallery
		}
		category, err := strconv.ParseInt(get("category").String, 10, 32)
		if err != nil {
			category = 0
		}
		data["ehv:"+gid] = &gallery{title: get("title").String, japanese: get("titlejpn"), token: get("token"),
			keepToken: omitted("token"), keepCategory: omitted("category"),
			language: get("simplelanguage"), category: exportCategories[category], categoryID: int(category), copies: r.copies}
	}
	err = exportRows(ctx, db, "gallery_tags", exportTagFields, func(gid string, fields exportRow) {
		g := data["ehv:"+gid]
		if g == nil {
			return
		}
		// Preserve the legacy tag order because it determines ComicInfo bytes.
		for i, ns := range exportTagFields {
			names := []string{fields[ns].String}
			if i >= 6 {
				names, ns = strings.Split(names[0], ","), "tag"
			}
			for _, name := range names {
				if name = strings.TrimSpace(name); name != "" {
					g.tags = append(g.tags, TagKey{ns, name})
				}
			}
		}
	})
	return data, err
}

type exportRow map[string]sql.NullString

// Table names are fixed by the caller. Only allowlisted columns enter the
// projection. Do not read unrelated cached blobs or browsing history.
func exportRows(ctx context.Context, db *sql.DB, table string, wanted []string, visit func(string, exportRow)) error {
	var exists bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND lower(name)=?)", table).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		if table == "downloads" {
			return ErrEHExportInvalid
		}
		return nil
	}
	cols, err := db.QueryContext(ctx, "SELECT * FROM "+table+" LIMIT 0")
	if err != nil {
		return err
	}
	names, err := cols.Columns()
	cols.Close()
	if err != nil {
		return err
	}
	var fields, projection []string
	for _, name := range names {
		k := strings.ReplaceAll(strings.ToLower(name), "_", "")
		if k == "gid" || slices.Contains(wanted, k) {
			projection = append(projection, "["+name+"]")
			fields = append(fields, k)
		}
	}
	key := slices.Index(fields, "gid")
	if key < 0 {
		return ErrEHExportInvalid
	}
	rows, err := db.QueryContext(ctx, "SELECT "+strings.Join(projection, ",")+" FROM "+table)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]sql.NullString, len(fields))
	dest := make([]any, len(fields))
	for i := range values {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		gid := values[key].String
		if !ehGID.MatchString(gid) {
			continue
		}
		r := make(exportRow)
		for i, v := range values {
			// Keep the presence of an explicit NULL. If two spellings map
			// to one field, a NULL does not displace a non-NULL value.
			if i != key && (v.Valid || !r[fields[i]].Valid) {
				r[fields[i]] = v
			}
		}
		visit(gid, r)
	}
	return rows.Err()
}
