package library

import (
	"database/sql"
	"errors"
	"reflect"
	"slices"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/tasks"
)

const localPreviewPhase = "local_preview"

// Keep the latest preview outside task events, recent progress and the
// persisted unread result. Acknowledging the task does not consume it.
type localPreviewTask struct {
	id       string
	database string
	preview  LocalPreview
	cache    *local.PreviewCache
	newPaths map[string]bool
}

func (p *localPreviewTask) scan(src local.Source, report func(int, int, string)) (local.Inventory, error) {
	inv, cache, err := local.ScanForPreview(src, report)
	p.cache = cache
	return inv, err
}

func (p *localPreviewTask) cacheFor(input localScanInput, token string, choices []LocalChoice) *local.PreviewCache {
	if p == nil || p.database != input.database || p.preview.Source.ID != input.src.ID || p.preview.Token != token {
		return nil
	}
	// Importing a changed original detaches its old record even if the caller
	// omitted the GID. Re-read the entire batch for any existing-book action.
	for _, c := range choices {
		if (c.Action != "import" && c.Action != "ignore") || !p.newPaths[c.Path] {
			return nil
		}
	}
	return p.cache
}

type LocalPreviewRef struct {
	Task   string `json:"task"`
	Source string `json:"source"`
}

// A reloaded window can reconnect without fetching the whole inventory.
func (s *Service) PendingLocalPreview() *LocalPreviewRef {
	saved := s.preview.Load()
	if saved == nil || s.tasks.Running() {
		return nil
	}
	return &LocalPreviewRef{Task: saved.id, Source: saved.preview.Source.ID}
}

func (s *Service) StartLocalPreview(id string) (string, error) {
	return s.startTask(localPreviewPhase, func(db *sql.DB, paths Paths, report tasks.Report) (tasks.Result, error) {
		src, err := localScanSource(db, id)
		if err != nil {
			return tasks.Result{}, err
		}
		saved := &localPreviewTask{database: paths.Database}
		inv, root, err := readLocalInventory(src, "扫描", report, saved.scan)
		if err != nil {
			return tasks.Result{}, err
		}
		// Do not hold a write transaction while hashing the originals. Build
		// the confirmation token from the same revision we commit below.
		result := tasks.Result{SourceID: id, SourceName: src.Name}
		var preview LocalPreview
		err = inTransaction(db, func(tx *sql.Tx) error {
			var before, after int64
			if err := tx.QueryRow("SELECT total_changes()").Scan(&before); err != nil {
				return err
			}
			scope := scanScope{mode: quickScan, localSource: id}
			if err := reconcile(tx, paths, readableScanRoot(paths.Kavita), scope, report, &result); err != nil {
				return err
			}
			input, err := readLocalScanInput(tx, paths.Database, id, report)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(src, input.src) {
				return errLocalExpired
			}
			preview, err = input.preview(tx, inv, root)
			if err != nil {
				return err
			}
			if err := tx.QueryRow("SELECT total_changes()").Scan(&after); err != nil {
				return err
			}
			result.LibraryChanged = before != after
			return nil
		})
		if err != nil {
			return tasks.Result{}, err
		}
		preview.rankChapters()
		result.Total, result.PreviewWarnings = len(preview.Items), len(preview.Warnings)
		saved.newPaths = make(map[string]bool)
		for i, c := range preview.Items {
			// A pointer into the input slice would keep every local book in
			// the working library alive for the lifetime of this preview.
			if c.Current != nil {
				current := *c.Current
				preview.Items[i].Current = &current
			}
			if c.State == "new" {
				result.New++
			}
			if c.State == "new" || c.State == "duplicate" {
				saved.newPaths[c.Item.Path] = true
			}
			result.PreviewWarnings += len(c.Item.Warnings)
		}
		report(result.Total, result.Total, result.SourceName+" · 已生成预览")
		// The worker holds the writer until after publishing its preview.
		current, _ := s.tasks.Progress("")
		saved.id, saved.preview = current.ID, preview
		s.preview.Store(saved)
		return result, nil
	})
}

func (s *Service) LocalPreviewResult(taskID string) (LocalPreview, error) {
	saved := s.preview.Load()
	if saved == nil || saved.id != taskID {
		return LocalPreview{}, errors.New("扫描预览已失效，请重新扫描。")
	}
	// Other jobs may already have evicted this ID from recent progress.
	if p, _ := s.tasks.Progress(""); p.ID == taskID && p.Status != "completed" {
		return LocalPreview{}, errors.New("扫描预览尚未完成。")
	}
	return saved.preview, nil
}

func (s *Service) StartLocalApply(id, token string, choices []LocalChoice) (string, error) {
	// The worker must see the exact selection and edits submitted at launch.
	choices = slices.Clone(choices)
	for i, c := range choices {
		choices[i].Batch = slices.Clone(c.Batch)
		for j, edit := range c.Batch {
			choices[i].Batch[j].Tags = slices.Clone(edit.Tags)
		}
		if c.Metadata != nil {
			m := *c.Metadata
			m.Tags = slices.Clone(m.Tags)
			choices[i].Metadata = &m
		}
	}
	return s.startTask("local_apply", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		return s.applyLocal(db, p, id, token, choices, s.preview.Load(), report)
	})
}
