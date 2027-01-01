package library

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/safepath"
	"github.com/ulleo/ucm/internal/tasks"
)

func (s *Service) StartPackAll() (string, error) {
	return s.startTask("packing", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		return (packStorage{Progress: s.tasks.UpdatePack}).runBatch(db, p, report, nil, true, s.logPackMetrics)
	})
}

// As in the legacy packer, placement alone determines eligibility.
func allPackGIDs(db *sql.DB) ([]string, error) {
	rows, err := db.Query("SELECT gid FROM manga WHERE target_folder IS NOT NULL AND target_folder <> '_unknown' ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var gids []string
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, err
		}
		gids = append(gids, gid)
	}
	return gids, rows.Err()
}

func (s *Service) StartBatchPack(gids []string) (string, error) {
	gids = slices.Clone(gids)
	return s.startTask("packing", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		return (packStorage{Progress: s.tasks.UpdatePack}).runBatch(db, p, report, gids, false, s.logPackMetrics)
	})
}

// Capture the confirmed selection before handing it to the background task.
// A work can appear in multiple branches. Only its first occurrence counts.
func (s *Service) StartBatchRepack(gids []string, forceColor bool) (string, error) {
	selected := make([]string, 0, len(gids))
	seen := make(map[string]bool, len(gids))
	for _, gid := range gids {
		if !seen[gid] && strings.TrimSpace(gid) != "" {
			selected = append(selected, gid)
			seen[gid] = true
		}
	}
	if len(selected) == 0 {
		return "", errors.New("请选择要重打的漫画。")
	}
	return s.startTask("packing", func(db *sql.DB, p Paths, report tasks.Report) (tasks.Result, error) {
		disk := packStorage{Progress: s.tasks.UpdatePack, forceRepack: true, forceColor: forceColor}
		return disk.runBatch(db, p, report, selected, false, s.logPackMetrics)
	})
}

// Avoid scanning all tags for short selections.
const preloadTagsAt = 64

func packBatch(pool *sql.DB, p Paths, report tasks.Report, gids []string) (tasks.Result, error) {
	return (packStorage{}).batch(pool, p, report, gids)
}

func (disk packStorage) batch(pool *sql.DB, p Paths, report tasks.Report, gids []string) (tasks.Result, error) {
	return disk.runBatch(pool, p, report, gids, false, nil)
}

func (disk packStorage) runBatch(pool *sql.DB, p Paths, report tasks.Report, gids []string, all bool, record func(packMetrics)) (r tasks.Result, err error) {
	started := time.Now()
	var stats packStats
	stats.Scope = "batch"
	if record != nil {
		defer func() { record(stats.summary(r, err, time.Since(started))) }()
	}
	if all {
		stats.Scope = "all"
		gids, err = allPackGIDs(pool)
		if err != nil {
			return r, err
		}
	}
	r.Total = len(gids)
	r.ForceColor = disk.forceColor
	if err := disk.checkSettings(p); err != nil {
		return r, err
	}
	conn, err := pool.Conn(context.Background())
	if err != nil {
		return r, err
	}
	defer conn.Close()
	db := &packSession{Conn: conn}
	if len(gids) >= preloadTagsAt {
		db.preloadTags(p)
	}
	tracker := packTracker{
		update: disk.Progress, start: started, sample: started, total: r.Total,
		state: tasks.PackProgress{All: all, Stage: "checking"},
	}
	pipeline := packPipeline{tracker: &tracker, stats: &stats}
	for i, gid := range gids {
		report(i+1, r.Total, "正在打包 · "+gid)
		if disk.Progress != nil {
			tracker.processed(r)
		}
		var planningWarnings []string
		job, reusable := pipeline.take(db, p, i)
		if job != nil && !reusable {
			stats.Replanned++
			stats.addWork(i+1, job)
			if issue := errors.Join(job.tempErr, job.close(p)); issue != nil {
				planningWarnings = append(planningWarnings, issue.Error())
			}
			job = nil
		}
		book, skip, err := db.batchBook(p, gid, job, disk.forceRepack)
		if !skip && book.SeriesCount > 1 {
			planningWarnings = append(planningWarnings, seriesPackWarning(book.SeriesCount))
		}
		// Report planning warnings even on failure or skip. Only a successful
		// pack should also associate them with the book's current CBZ.
		for _, warning := range planningWarnings {
			r.Warnings = append(r.Warnings, gid+"："+warning)
		}
		if skip {
			// Only a fully verified archive can skip packing.
			cleared, issueErr := clearBookIssue(db, gid, issuePack, issueArchive)
			if issueErr != nil {
				r.Warnings = append(r.Warnings, gid+"：清除打包错误失败："+issueErr.Error())
			}
			db.changes += cleared
			r.Skipped++
			continue
		}
		if job == nil && err == nil {
			job, err = disk.startPack(db, p, book)
			if err == nil {
				pipeline.prepare(db, p, i, job, gids[i+1:])
			}
		}
		var result *PackResult
		if err == nil {
			if len(planningWarnings) > 0 {
				job.result.Skipped = append(planningWarnings, job.result.Skipped...)
			}
			if disk.Progress != nil && tracker.state.Stage != "publishing" {
				tracker.publish(i, len(pipeline.pending.jobs)+1)
			}
			result, err = job.finish(db, p)
			stats.addWork(i+1, job)
		}
		if err != nil {
			stage := "prepare"
			if job != nil && job.stage != "" {
				stage = job.stage
			}
			stats.failure(stage)
			err = db.packFailed(p, gid, err)
			r.Failed++
			r.Errors = append(r.Errors, gid+"："+err.Error())
			continue
		}
		r.Success++
		r.ForcedColorPages += result.ForcedColorPages
		pipeline.prefetch(db, p, job, gids[i+1:])
		stats.Pages += result.Pages
		stats.Bytes += job.prepared.Size()
		if extra := result.Skipped[len(planningWarnings):]; len(extra) > 0 {
			r.Warnings = append(r.Warnings, gid+"："+strings.Join(extra, "，"))
		}
	}
	return r, nil
}

// A rename can free a preferred name even when the old file is missing.
// Finish moves and replacements before choosing names for subsequent books.
func (j *packJob) independent() bool {
	return j.old.info == nil && j.target.info == nil &&
		(j.book.PackedPath == "" || j.book.PackedPath == j.target.rel)
}

// Each group keeps its original catalog even if a preceding commit,
// trigger or recovery invalidates the session's current snapshot.
type packGroup struct {
	jobs        []*packJob
	plannedWith *cbz.Catalog
}

type packPipeline struct {
	pending, next packGroup
	writers       packWriters
	writing       sync.WaitGroup
	tracker       *packTracker
	stats         *packStats
}

// Only the batch owner plans, promotes and publishes jobs. Even the first
// job of a prefetched group must pass the normal reuse check.
func (q *packPipeline) take(db *packSession, p Paths, index int) (*packJob, bool) {
	if len(q.pending.jobs) == 0 && len(q.next.jobs) > 0 {
		q.pending, q.next = q.next, packGroup{}
		if q.tracker.update != nil {
			q.tracker.promote(index)
		}
		start := time.Now()
		q.writing.Wait()
		syncGroup(q.pending.jobs)
		q.stats.wait += time.Since(start)
	}
	if len(q.pending.jobs) == 0 {
		return nil, false
	}
	job := q.pending.jobs[0]
	q.pending.jobs = q.pending.jobs[1:]
	return job, db.reusable(job, p, q.pending.plannedWith)
}

// Replanning a single book must not overwrite a queued group or borrow
// either reusable writer until the background group releases both.
func (q *packPipeline) prepare(db *packSession, p Paths, index int, first *packJob, remaining []string) {
	group := packGroup{jobs: []*packJob{first}, plannedWith: db.catalog}
	if first.independent() && len(q.pending.jobs) == 0 && len(q.next.jobs) == 0 {
		group.extend(db, p, first.packStorage, remaining, nil)
		q.stats.Prefetched += len(group.jobs) - 1
		q.pending = group
		q.pending.jobs = group.jobs[1:]
	}
	start := time.Now()
	q.writing.Wait()
	if q.tracker.update != nil {
		q.tracker.begin(index, group.jobs)
	}
	q.writers.write(group.jobs)
	syncGroup(group.jobs)
	q.stats.wait += time.Since(start)
}

// Let the first book commit before planning more work. A shorter group
// stopped at a dependency or the end of the request, so don't look past it.
func (q *packPipeline) prefetch(db *packSession, p Paths, first *packJob, remaining []string) {
	pending := q.pending.jobs
	if len(pending) != syncGroupSize-1 || len(remaining) <= len(pending) || !first.independent() || db.catalog != q.pending.plannedWith {
		return
	}
	q.next = packGroup{plannedWith: db.catalog}
	q.next.extend(db, p, first.packStorage, remaining[len(pending):], pending)
	if jobs := q.next.jobs; len(jobs) > 0 {
		q.stats.Prefetched += len(jobs)
		if q.tracker.update != nil {
			q.tracker.prefetch(jobs)
		}
		q.writing.Go(func() { q.writers.write(jobs) })
	}
}

// An external copy may have restored a missing CBZ since planning. In that
// case check it from scratch, including the ordinary packed/skip decision.
func (db *packSession) reusable(j *packJob, p Paths, plannedWith *cbz.Catalog) bool {
	_, err := os.Lstat(j.target.dest)
	if !os.IsNotExist(err) {
		return false
	}
	if db.refresh(db, p) != nil {
		return false
	}
	if db.catalog == plannedWith {
		return true
	}
	// A failure or trigger invalidates the snapshot, not necessarily the CBZ.
	// Check both the contents and the choice of name against the new catalog.
	book, err := db.loadBook(db, p, j.book.GID)
	if err != nil || !reflect.DeepEqual(book, j.book) {
		return false
	}
	next, err := j.packStorage.plan(db, p, book)
	return err == nil && next.independent() && next.originalRoot == j.originalRoot && reflect.DeepEqual(next.local, j.local) &&
		next.target.rel == j.target.rel && next.target.dest == j.target.dest
}

const syncGroupSize = 16

// Stop at the first dependency. Its normal turn will see every preceding
// commit or rollback, including any names that were freed or claimed.
func (g *packGroup) extend(db *packSession, p Paths, disk packStorage, remaining []string, previous []*packJob) {
	for _, gid := range remaining[:min(len(remaining), syncGroupSize-len(g.jobs))] {
		book, err := db.loadBook(db, p, gid)
		if err != nil {
			break
		}
		next, err := disk.plan(db, p, book)
		if err != nil || db.catalog != g.plannedWith || !next.independent() {
			break
		}
		// Opening a temporary file may create its parent. Check both groups
		// first, so that directory cannot claim an earlier book's filename.
		if conflictsWithGroup(next, previous) || conflictsWithGroup(next, g.jobs) {
			break
		}
		if err := next.openTemp(true); err != nil {
			break
		}
		g.jobs = append(g.jobs, next)
	}
}

func conflictsWithGroup(next *packJob, group []*packJob) bool {
	for _, prev := range group {
		if prev.book.GID == next.book.GID || safepath.Overlaps(prev.target.dest, next.target.dest) {
			return true
		}
	}
	return false
}

// Two reusable buffers per batch, regardless of archive size or group length.
type packWriters [2]*bufio.Writer

func (writers *packWriters) write(group []*packJob) {
	for i := range min(len(group), len(writers)) {
		if writers[i] == nil {
			writers[i] = bufio.NewWriterSize(nil, 4<<20)
		}
	}
	if len(group) == 1 {
		group[0].writeTemp(writers[0])
		return
	}
	jobs := make(chan *packJob, len(group))
	for _, job := range group {
		jobs <- job
	}
	close(jobs)
	var workers sync.WaitGroup
	for _, buffer := range writers {
		workers.Go(func() {
			for job := range jobs {
				job.writeTemp(buffer)
				job.stageTemp()
			}
		})
	}
	workers.Wait()
}

// All write handles stay with their original jobs. Finish the entire
// group's full sync and close before publishing its first CBZ.
func syncGroup(group []*packJob) {
	if len(group) == 1 {
		group[0].syncTemp()
		return
	}
	var workers sync.WaitGroup
	for _, job := range group {
		workers.Go(job.syncTemp)
	}
	workers.Wait()
}
