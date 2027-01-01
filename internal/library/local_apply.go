package library

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/tasks"
)

type LocalChoice struct {
	Path     string          `json:"path"`
	Action   string          `json:"action"`
	GID      string          `json:"gid"`
	Metadata *local.Metadata `json:"metadata"`
	Batch    []BatchTagEdit  `json:"batch,omitempty"`
}

func (s *Service) ApplyLocal(id, token string, choices []LocalChoice) error {
	return WithWritable(s, func(db *sql.DB, p Paths) error {
		_, err := s.applyLocal(db, p, id, token, choices, nil, func(int, int, string) {})
		return err
	})
}

func (s *Service) applyLocal(db *sql.DB, p Paths, id, token string, choices []LocalChoice, saved *localPreviewTask, report tasks.Report) (tasks.Result, error) {
	var result tasks.Result
	var expired bool
	err := inTransaction(db, func(tx *sql.Tx) error {
		input, err := readLocalScanInput(tx, p.Database, id, report)
		if err != nil {
			return err
		}
		cache := saved.cacheFor(input, token, choices)
		scan, err := input.scan(tx, "复核", report, cache.Recheck)
		if err != nil {
			return err
		}
		if scan.Token != token {
			// A newly unreadable original invalidates the whole selection.
			// Commit only the scan findings, before applying any choices.
			expired = true
			return nil
		}
		result = tasks.Result{SourceID: id, SourceName: scan.Source.Name, Total: len(choices)}
		writing := scan.Source.Name + " · 正在写入工作库"
		report(0, result.Total, writing)
		candidates := make(map[string]LocalCandidate, len(scan.Items))
		for _, c := range scan.Items {
			candidates[c.Item.Path] = c
		}
		ignored := len(scan.Source.Ignored)
		merged := false
		used := make(map[string]bool)
		for i, choice := range choices {
			c, ok := candidates[choice.Path]
			if c.State == "reconnect" && c.GID == "" && slices.Contains(c.Matches, choice.GID) {
				c.GID = choice.GID
			}
			if !ok || (choice.GID != "" && choice.GID != c.GID) {
				return errLocalExpired
			}
			if c.GID != "" {
				if used[c.GID] {
					return errLocalExpired
				}
				used[c.GID] = true
			}
			delete(candidates, choice.Path)
			switch {
			case choice.Action == "reapply" && c.State == "same":
				if err := reapplyLocal(tx, c, choice); err != nil {
					return err
				}
			case choice.Action == "move" && c.State == "moved",
				choice.Action == "reconnect" && c.State == "reconnect" && c.GID != "",
				choice.Action == "replace" && c.State == "changed":
				if c.Item.Kind == "merge" {
					keepLocalMerge(&scan.Source, c.Item.Path)
					merged = true
				}
				if err := linkLocalBook(tx, scan.Source, c); err != nil {
					return err
				}
			case choice.Action == "cleanup" && c.State == "missing":
				if info, err := os.Stat(scan.Source.Root); err != nil || !info.IsDir() {
					return errLocalExpired
				}
				if _, err := os.Lstat(filepath.Join(scan.Source.Root, filepath.FromSlash(c.Item.Path))); !os.IsNotExist(err) {
					return errLocalExpired
				}
				if err := removeLocalBook(tx, c.GID); err != nil {
					return err
				}
			case choice.Action == "ignore" && (c.State == "new" || c.State == "duplicate"):
				scan.Source.Ignored = append(scan.Source.Ignored, local.Ignored{Path: c.Item.Path, Hash: c.Item.Hash})
			case choice.Action == "import" && (c.State == "new" || c.State == "changed" || c.State == "duplicate"):
				if c.State == "changed" {
					r, err := loadLocalRecord(tx, c.GID)
					if err != nil {
						return err
					}
					if err := detachLocalBook(tx, c.GID, r); err != nil {
						return err
					}
				}
				if err := importLocal(tx, scan.Source, c.Item, choice); err != nil {
					return err
				}
				result.New++
			default:
				return errLocalExpired
			}
			report(i+1, result.Total, writing)
		}
		if merged {
			books, err := readLocalBooks(tx)
			if err != nil {
				return err
			}
			if err := checkLocalBoundaries(scan.Source, books); err != nil {
				return err
			}
		}
		if merged || len(scan.Source.Ignored) > ignored {
			return setLocalConfig(tx, localSourceKey+id, scan.Source)
		}
		return nil
	})
	if err != nil {
		return tasks.Result{}, err
	}
	if expired {
		return tasks.Result{}, errLocalExpired
	}
	s.preview.Store(nil)
	result.Success = result.Total
	return result, nil
}

func setLocalOriginal(r *local.Record, src local.Source, item local.Item) string {
	r.SourceID, r.Path, r.Kind = src.ID, item.Path, item.Kind
	r.MergeAnchor = item.MergeAnchor
	r.Hash, r.Payload = item.Hash, item.Payload
	return filepath.Join(src.Root, filepath.FromSlash(item.Path))
}

func linkLocalBook(tx *sql.Tx, src local.Source, c LocalCandidate) error {
	r, err := loadLocalRecord(tx, c.GID)
	if err != nil {
		return err
	}
	path := setLocalOriginal(&r, src, c.Item)
	var status string
	var registered bool
	if err := tx.QueryRow(`UPDATE manga SET source_path=?,updated_at=? WHERE gid=?
 RETURNING status,coalesce(packed_path,'')<>''`, path, timestamp(), c.GID).Scan(&status, &registered); err != nil {
		return err
	}
	if c.State == "changed" && registered {
		switch status {
		case "packed":
			err = MarkStale(tx, c.GID)
		case "pending", "error":
			// A manual status change does not clear a previous registration.
			_, err = tx.Exec("UPDATE manga SET status='organized' WHERE gid=?", c.GID)
		}
		if err != nil {
			return err
		}
	}
	if err := setBookIssue(tx, c.GID, issueLocal, ""); err != nil {
		return err
	}
	return saveLocalRecord(tx, c.GID, r)
}

func importLocal(tx *sql.Tx, src local.Source, item local.Item, choice LocalChoice) error {
	gid := "local:" + uuid.NewString()
	var r local.Record
	path := setLocalOriginal(&r, src, item)
	m := acceptedMetadata(&r, item.Metadata, local.Metadata{}, choice.Metadata)
	if strings.TrimSpace(m.Title) == "" {
		return errors.New("请填写原标题。")
	}
	now := timestamp()
	_, err := tx.Exec(`INSERT INTO manga(gid,title,language,category,notes,url,source_path,status,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,'pending',?,?)`, gid, m.Title, m.Language, m.Category, m.Notes, m.URL, path, now, now)
	if err != nil {
		return err
	}
	if err := applyLocalTags(tx, gid, nil, &r, item.Metadata, m); err != nil {
		return err
	}
	r.Metadata = m
	return choice.saveMetadata(tx, gid, r)
}

func addLocalTag(tx *sql.Tx, gid string, tag local.Tag, origin string) error {
	if strings.TrimSpace(tag.Name) == "" || strings.TrimSpace(tag.Namespace) == "" {
		return errors.New("请输入标签命名空间和名称。")
	}
	now := timestamp()
	source := origin
	if origin == "manual" {
		source = "user"
	}
	if _, err := tx.Exec(`INSERT INTO tag_definitions(namespace,name,source,created_at,updated_at)
 VALUES(?,?,?,?,?) ON CONFLICT(namespace,name) DO NOTHING`, tag.Namespace, tag.Name, source, now, now); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO tags(manga_gid,tag_def_id,origin,created_at)
 SELECT ?1,id,?2,?3 FROM tag_definitions d WHERE namespace=?4 AND name=?5
 AND NOT EXISTS(SELECT 1 FROM tags WHERE manga_gid=?1 AND tag_def_id=d.id)`, gid, origin, now, tag.Namespace, tag.Name)
	return err
}
