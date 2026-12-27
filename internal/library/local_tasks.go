package library

import (
	"database/sql"
	"errors"
	"slices"

	"github.com/ulleo/ucm/internal/tasks"
)

const localPreviewPhase = "local_preview"

// Keep the latest preview outside task events, recent progress and the
// persisted unread result. Acknowledging the task does not consume it.
type localPreviewTask struct {
	id      string
	preview LocalPreview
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
	return s.startTask(localPreviewPhase, func(_ *sql.DB, _ Paths, report tasks.Report) (tasks.Result, error) {
		preview, err := s.previewLocal(id, report)
		if err != nil {
			return tasks.Result{}, err
		}
		result := tasks.Result{
			SourceID: id, SourceName: preview.Source.Name,
			Total: len(preview.Items), PreviewWarnings: len(preview.Warnings),
		}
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
			result.PreviewWarnings += len(c.Item.Warnings)
		}
		report(result.Total, result.Total, result.SourceName+" · 已生成预览")
		// The worker holds the writer until after publishing its preview.
		current, _ := s.tasks.Progress("")
		s.preview.Store(&localPreviewTask{id: current.ID, preview: preview})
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
		if c.Metadata != nil {
			m := *c.Metadata
			m.Tags = slices.Clone(m.Tags)
			choices[i].Metadata = &m
		}
	}
	return s.startTask("local_apply", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		return s.applyLocal(db, p, id, token, choices, report)
	})
}
