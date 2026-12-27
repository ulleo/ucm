package library

import (
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/ulleo/ucm/internal/local"
)

// Explicit corrections win. On reapplication preserve earlier corrections,
// including empty values and fields the user changed in the detail editor.
func acceptedMetadata(r *local.Record, proposed, current local.Metadata, edit *local.Metadata) local.Metadata {
	m := proposed
	if edit != nil {
		m = *edit
	}
	old := r.Metadata
	field := func(key string, value *string, automatic, previous, confirmed string) {
		manual := slices.Contains(r.Manual, key)
		if *value == automatic {
			if !manual && confirmed == previous {
				return
			}
			*value = confirmed
		}
		if !manual {
			r.Manual = append(r.Manual, key)
		}
	}
	field("title", &m.Title, proposed.Title, old.Title, current.Title)
	field("language", &m.Language, proposed.Language, old.Language, current.Language)
	field("category", &m.Category, proposed.Category, old.Category, current.Category)
	field("notes", &m.Notes, proposed.Notes, old.Notes, current.Notes)
	field("url", &m.URL, proposed.URL, old.URL, current.URL)
	field("series", &m.Series, proposed.Series, old.Series, current.Series)
	field("volume", &m.Volume, proposed.Volume, old.Volume, current.Volume)
	field("number", &m.Number, proposed.Number, old.Number, current.Number)
	field("folder", &m.Folder, proposed.Folder, old.Folder, current.Folder)
	return m
}

func reapplyLocal(tx *sql.Tx, c LocalCandidate, choice LocalChoice) error {
	r, err := loadLocalRecord(tx, c.GID)
	if err != nil {
		return err
	}
	m := acceptedMetadata(&r, c.Item.Metadata, *c.Current, choice.Metadata)
	if strings.TrimSpace(m.Title) == "" && c.Current.Title != "" {
		return errors.New("请填写原标题。")
	}
	d, err := readDetail(tx, c.GID)
	if err != nil {
		return err
	}
	before, err := d.packedBook(tx)
	if err != nil {
		return err
	}
	changes := MangaEdit{Title: &m.Title, Language: &m.Language, Category: &m.Category, Notes: &m.Notes, URL: &m.URL}
	if err := changes.apply(tx, d); err != nil {
		return err
	}
	if err := applyLocalTags(tx, c.GID, d.Tags, &r, c.Item.Metadata, m); err != nil {
		return err
	}
	r.Metadata = m
	if err := choice.saveMetadata(tx, c.GID, r); err != nil {
		return err
	}
	return MarkChanged(tx, before)
}

// Apply staged edits to the result of the normal import or rule reapplication.
// This includes manual tags and exclusions that aren't in the detected metadata.
func (choice LocalChoice) saveMetadata(tx *sql.Tx, gid string, r local.Record) error {
	if err := saveLocalRecord(tx, gid, r); err != nil || len(choice.Batch) == 0 {
		return err
	}
	d, err := readDetail(tx, gid)
	if err != nil {
		return err
	}
	for _, edit := range choice.Batch {
		if _, err := applyBatchTags(tx, d, edit); err != nil {
			return err
		}
	}
	return nil
}

func applyLocalTags(tx *sql.Tx, gid string, current []Tag, r *local.Record, proposed, accepted local.Metadata) error {
	for _, tag := range proposed.Tags {
		if !slices.Contains(accepted.Tags, tag) && !slices.Contains(r.Excluded, tag) {
			r.Excluded = append(r.Excluded, tag)
		}
	}
	for _, tag := range current {
		if tag.Origin != "local" {
			continue
		}
		key := local.Tag{Namespace: tag.Namespace, Name: tag.Name}
		query := "DELETE FROM tags WHERE id=?"
		if slices.Contains(accepted.Tags, key) {
			if slices.Contains(proposed.Tags, key) {
				continue
			}
			// A correction can explicitly keep an old automatic tag. Preserve its order.
			query = "UPDATE tags SET origin='manual' WHERE id=?"
		}
		if _, err := tx.Exec(query, tag.ID); err != nil {
			return err
		}
	}
	for _, key := range accepted.Tags {
		origin := "local"
		if !slices.Contains(proposed.Tags, key) {
			origin = "manual"
			r.Excluded = slices.DeleteFunc(r.Excluded, func(t local.Tag) bool { return t == key })
		} else if slices.Contains(r.Excluded, key) {
			continue
		}
		if err := addLocalTag(tx, gid, key, origin); err != nil {
			return err
		}
	}
	return nil
}
