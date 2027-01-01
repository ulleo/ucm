package library

import (
	"archive/zip"
	"bytes"
	"cmp"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

type targetDescription struct {
	XMLName                                         xml.Name `xml:"ComicInfo"`
	IDs                                             []string `xml:"Gid"`
	Title, SubTitle, Notes, Genre, LanguageISO, Web string
	Series, Number, Format, Tags                    string
}

var targetEHV = regexp.MustCompile(`^ehv:\p{Nd}+$`)

func readTargetDescription(z *zip.Reader) (targetDescription, []byte, error) {
	var doc targetDescription
	var raw bytes.Buffer
	var count int
	var firstErr error
	for _, entry := range z.File {
		if !strings.EqualFold(entry.Name, "ComicInfo.xml") {
			continue
		}
		count++
		// Inventory needs every readable Gid, even after a broken description.
		if err := doc.readEntry(entry, &raw); err != nil {
			firstErr = cmp.Or(firstErr, err)
		}
	}
	if firstErr != nil {
		return doc, nil, firstErr
	}
	if count != 1 {
		return doc, nil, errors.New("根目录必须且只能有一份 ComicInfo.xml")
	}
	if len(doc.IDs) != 1 || !targetEHV.MatchString(doc.IDs[0]) && !local.ValidGID(doc.IDs[0]) {
		return doc, nil, errors.New("ComicInfo 的 Gid 缺失、冲突或格式不正确")
	}
	if strings.HasPrefix(doc.IDs[0], "local:") {
		if err := local.CheckArchive(z); err != nil {
			// The sole description is valid even though the pages are not.
			return doc, raw.Bytes(), err
		}
	}
	return doc, raw.Bytes(), nil
}

func (doc *targetDescription) readEntry(entry *zip.File, raw *bytes.Buffer) error {
	if entry.UncompressedSize64 > 8<<20 || !entry.Mode().IsRegular() {
		return errors.New("ComicInfo 文件过大或不是普通文件")
	}
	raw.Reset()
	if err := cbz.CopyVerifiedEntry(raw, entry); err != nil {
		return err
	}
	if err := cbz.DecodeMetadata(bytes.NewReader(raw.Bytes()), doc); err != nil {
		return fmt.Errorf("ComicInfo 格式不正确：%w", err)
	}
	return nil
}

// Recover only values that survive packaging. In particular, a series Title
// is usually composed from other fields and is never the original title.
func (doc targetDescription) insert(tx *sql.Tx, rel string) error {
	parts := strings.Split(rel, "/")
	if len(parts) < 2 || len(parts) > 3 || doc.Title == "" || doc.Series == "" {
		return errors.New("无效的目录层级或书名")
	}
	gid, folder, title, chapter := doc.IDs[0], parts[0], doc.Title, doc.Number
	member, special := len(parts) == 3, doc.Format == "Special"
	if member {
		switch {
		case special:
			if chapter != "" {
				chapter = strings.TrimLeft(strings.TrimPrefix(doc.Number, "SP"), "0")
				if chapter == "" {
					chapter = "0"
				}
			}
			if doc.SubTitle == "" {
				prefix := doc.Series + " "
				if doc.Number != "" {
					prefix += doc.Number + " "
				}
				title = strings.TrimPrefix(title, prefix)
			}
		case chapter == "":
			// For an unnumbered regular member the filename, not the XML title,
			// determines the stem. The generated path and XML are checked below.
			stem := parts[2][:len(parts[2])-len(".cbz")]
			title = strings.TrimSuffix(stem, cbz.GIDSuffix(gid))
		}
	}
	now := timestamp()
	_, err := tx.Exec(`INSERT INTO manga(gid,title,final_title,sub_title,notes,category,language,url,source_path,target_folder,is_special,status,created_at,updated_at)
 VALUES(?,'',?,?,?,?,?,?,'',?,?,'organized',?,?)`, gid, title, doc.SubTitle, doc.Notes, doc.Genre, doc.LanguageISO, doc.Web, folder, special, now, now)
	if err != nil {
		return err
	}
	if member {
		id, err := targetSeries(tx, folder, doc.Series)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO manga_series(series_id,manga_gid,chapter) VALUES(?,?,nullif(?,''))`, id, gid, chapter); err != nil {
			return err
		}
		if special && doc.SubTitle != "" {
			_, err = tx.Exec("INSERT INTO config(key,value,updated_at) VALUES(?,?,?)", cbz.RecoveredSubtitleKey(gid), doc.SubTitle, now)
			if err != nil {
				return err
			}
		}
	}
	return doc.insertTags(tx, gid, now)
}

func targetSeries(tx *sql.Tx, folder, name string) (int, error) {
	var count, id int
	err := tx.QueryRow(`WITH scope AS (`+seriesScopes+`)
 SELECT count(*),coalesce(min(id),0) FROM scope WHERE name=? AND folder=?`, name, folder).Scan(&count, &id)
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return createSeries(tx, NewSeries{Name: name, TargetFolder: folder})
	}
	var cross bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM manga_series ms JOIN manga m ON ms.manga_gid=m.gid WHERE ms.series_id=? AND m.target_folder IS NOT ?)`, id, folder).Scan(&cross); err != nil {
		return 0, err
	}
	if count != 1 || cross {
		return 0, errors.New("系列归属不唯一或跨目录，请手动核对")
	}
	return id, nil
}

// The packer emits Writer, Coser, Teams and Characters from the same rows as
// Tags. Reading only Tags preserves the order without duplicating these rows.
func (doc targetDescription) insertTags(tx *sql.Tx, gid, now string) error {
	seen := make(map[TagKey]bool)
	tags := strings.SplitSeq(doc.Tags, ", ")
	parse := cbz.ParseTag
	isLocal := strings.HasPrefix(gid, "local:")
	if isLocal && doc.Tags != "" {
		parse = cbz.ParseLocalTag
		values, err := cbz.SplitLocalTags(doc.Tags)
		if err != nil {
			return err
		}
		tags = slices.Values(values)
	}
	for raw := range tags {
		if raw == "" {
			continue
		}
		ns, name, display := parse(raw)
		if ns == "" || name == "" {
			return errors.New("标签缺少命名空间或原名")
		}
		_, suffix, _ := strings.Cut(name, "(")
		explicit := isLocal && strings.HasPrefix(raw, ":")
		if !explicit && strings.ContainsAny(ns, "()") || !isLocal && display == "" && strings.Contains(suffix, ":") {
			return errors.New("无法确认标签的命名空间或原名，请核对：" + raw)
		}
		key := TagKey{ns, name}
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, err := tx.Exec(`INSERT INTO tag_definitions(namespace,name,display_name,source,created_at,updated_at)
 VALUES(?,?,nullif(?,''),'cbz',?,?) ON CONFLICT(namespace,name) DO NOTHING`, ns, name, display, now, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO tags(manga_gid,tag_def_id,created_at) SELECT ?,id,? FROM tag_definitions WHERE namespace=? AND name=?`, gid, now, ns, name); err != nil {
			return err
		}
	}
	return nil
}
