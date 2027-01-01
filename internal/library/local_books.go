package library

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/local"
)

const localBookKey = "desktop.local_book:"

func loadLocalRecord(db sqliteReader, gid string) (local.Record, error) {
	var r local.Record
	var data string
	err := db.QueryRow("SELECT value FROM config WHERE key=?", localBookKey+gid).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	err = json.Unmarshal([]byte(data), &r)
	return r, err
}

func saveLocalRecord(tx *sql.Tx, gid string, r local.Record) error {
	return setLocalConfig(tx, localBookKey+gid, r)
}

type localBook struct {
	GID, SourcePath, PackedPath, Revision, ArchivePayload string
	Record                                                local.Record
	Current                                               local.Metadata
	ManualTags                                            []local.Tag
}

// A local book recovered from the target library may have only the registered
// CBZ fingerprint. Read the registration separately from the accepted original.
func readLocalBooks(db sqliteReader) ([]localBook, error) {
	// Membership and ordering edits need not update manga.updated_at.
	// Include all organizing decisions a cleanup would discard in the token.
	rows, err := db.Query(`SELECT m.gid,m.source_path,coalesce(m.packed_path,''),
 json_array(m.updated_at,m.title_japanese,m.final_title,m.sub_title,m.target_folder,m.status,m.is_special,
   (SELECT json_group_array(json_array(series_id,chapter,sort_order) ORDER BY series_id)
    FROM manga_series WHERE manga_gid=m.gid)),
 coalesce(a.value,''),coalesce(r.value,'{}'),m.title,coalesce(m.language,''),coalesce(m.category,''),
 coalesce(m.notes,''),coalesce(m.url,'') FROM manga m
 LEFT JOIN config r ON r.key=?||m.gid LEFT JOIN config a ON a.key=?||m.gid
 WHERE m.gid GLOB 'local:*' ORDER BY m.gid`, localBookKey, payloadKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var books []localBook
	for rows.Next() {
		var b localBook
		var raw string
		m := &b.Current
		if err := rows.Scan(&b.GID, &b.SourcePath, &b.PackedPath, &b.Revision, &b.ArchivePayload, &raw, &m.Title, &m.Language, &m.Category, &m.Notes, &m.URL); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &b.Record); err != nil {
			return nil, err
		}
		hints := b.Record.Metadata
		m.Folder, m.Series, m.Number, m.Volume = hints.Folder, hints.Series, hints.Number, hints.Volume
		books = append(books, b)
	}
	if err := rows.Err(); err != nil || len(books) == 0 {
		return books, err
	}
	byGID := make(map[string]*localBook, len(books))
	for i := range books {
		byGID[books[i].GID] = &books[i]
	}
	tags, err := db.Query(`SELECT t.manga_gid,d.namespace,d.name,coalesce(t.origin,'') FROM tags t
 JOIN tag_definitions d ON d.id=t.tag_def_id WHERE t.manga_gid GLOB 'local:*' ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer tags.Close()
	for tags.Next() {
		var gid, origin string
		var tag local.Tag
		if err := tags.Scan(&gid, &tag.Namespace, &tag.Name, &origin); err != nil {
			return nil, err
		}
		if b := byGID[gid]; b != nil {
			b.Current.Tags = append(b.Current.Tags, tag)
			if origin == "manual" {
				b.ManualTags = append(b.ManualTags, tag)
			}
		}
	}
	return books, tags.Err()
}

// Confirmation always refers to the same library and observed inputs.
func localToken(inputs ...any) (string, error) {
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(inputs); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var errLocalExpired = errors.New("来源、原件或工作库记录已变化，请重新预览。")

type LocalRemoval struct {
	Token  string `json:"token"`
	Keep   int    `json:"keep"`
	Remove int    `json:"remove"`
}

func localRemoval(db sqliteReader, path, id string) (LocalRemoval, []localBook, error) {
	var plan LocalRemoval
	src, err := readLocalSource(db, id)
	if err != nil {
		return plan, nil, err
	}
	books, err := readLocalBooks(db)
	if err != nil {
		return plan, nil, err
	}
	selected := books[:0]
	for _, b := range books {
		if b.Record.SourceID != id {
			continue
		}
		selected = append(selected, b)
		if b.PackedPath == "" {
			plan.Remove++
		} else {
			plan.Keep++
		}
	}
	plan.Token, err = localToken(path, src, selected)
	return plan, selected, err
}

func (s *Service) PreviewLocalRemoval(id string) (LocalRemoval, error) {
	return readSnapshot(s, func(db sqliteReader) (LocalRemoval, error) {
		plan, _, err := localRemoval(db, s.path, id)
		return plan, err
	})
}

func (s *Service) RemoveLocalSource(id, token string) error {
	var cached *localPreviewTask
	err := Write(s, func(tx *sql.Tx, p Paths) error {
		cached = s.preview.Load()
		plan, books, err := localRemoval(tx, p.Database, id)
		if err != nil {
			return err
		}
		if token != plan.Token {
			return errLocalExpired
		}
		for _, b := range books {
			if b.PackedPath != "" {
				if err := detachLocalBook(tx, b.GID, b.Record); err != nil {
					return err
				}
			} else if err := removeLocalBook(tx, b.GID); err != nil {
				return err
			}
		}
		_, err = tx.Exec("DELETE FROM config WHERE key=?", localSourceKey+id)
		return err
	})
	if err == nil && cached != nil && cached.preview.Source.ID == id {
		// Write released the library lock. Do not discard a newer preview.
		s.preview.CompareAndSwap(cached, nil)
	}
	return err
}

func detachLocalBook(tx *sql.Tx, gid string, r local.Record) error {
	if _, err := tx.Exec("UPDATE manga SET source_path='',updated_at=? WHERE gid=?", timestamp(), gid); err != nil {
		return err
	}
	r.SourceID, r.Path = "", ""
	if _, err := clearBookIssue(tx, gid, issueLocal, issueWebP); err != nil {
		return err
	}
	return saveLocalRecord(tx, gid, r)
}

func removeLocalBook(tx *sql.Tx, gid string) error {
	if err := registerArchive(tx, gid, ""); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM config WHERE key IN (?,?)", localBookKey+gid, cbz.RecoveredSubtitleKey(gid)); err != nil {
		return err
	}
	for _, statement := range []string{"DELETE FROM tags WHERE manga_gid=?", "DELETE FROM manga_series WHERE manga_gid=?"} {
		if _, err := tx.Exec(statement, gid); err != nil {
			return err
		}
	}
	result, err := tx.Exec("DELETE FROM manga WHERE gid=? AND coalesce(packed_path,'')=''", gid)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errLocalExpired
	}
	return clearBookIssues(tx, gid)
}
