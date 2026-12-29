package library

import (
	"context"
	"errors"
	"sync"

	"github.com/ulleo/ucm/internal/cbz"
	"github.com/ulleo/ucm/internal/tasks"
)

// Only the owner touches SQLite, syncs files, verifies backups and publishes.
// The worker owns one open temporary file until the owner joins it.
type webPPipeline struct {
	*webPLibrary
	descriptions targetDescriptionCache
	next         *webPConversion
	planErr      error
	writing      sync.WaitGroup
	cancel       context.CancelFunc
}

type webPConversion struct {
	item        WebPItem
	old         webPArchive
	job         *packJob
	plannedWith *cbz.Catalog
	changed     bool
}

func (l *webPLibrary) prepareConversion(item WebPItem) (*webPConversion, error) {
	old, err := l.lookupWebP(item.GID)
	if err != nil {
		return nil, err
	}
	if old.file.rel != item.Path || (old.registered != "" && old.registered != item.payload) {
		return nil, errors.New("盘点后 CBZ 已变化，请重新盘点。")
	}
	j := l.replacement(old)
	if err := l.openWebPTemp(j); err != nil {
		return nil, err
	}
	return &webPConversion{item: item, old: old, job: j, plannedWith: l.catalog}, nil
}

func (c *webPConversion) write(ctx context.Context) {
	c.changed, c.job.tempErr = c.job.convertWebP(ctx, &c.old, c.item)
}

func (q *webPPipeline) convert(remaining []WebPItem, r *tasks.Result, stopped func() bool) error {
	c, err := q.take(remaining[0])
	if err != nil {
		return err
	}
	if c.job.tempErr == nil && c.changed && len(remaining) > 1 && !stopped() {
		// The preceding publication may fix a planning error. In that case
		// retry in order instead of failing or counting the next book here.
		if next, err := q.prepareConversion(remaining[1]); err == nil {
			ctx, cancel := context.WithCancel(context.Background())
			q.next, q.cancel = next, cancel
			q.writing.Go(func() { next.write(ctx) })
		} else if stopWebPBatch(err) {
			// Preserve system errors for the correct book, even if opening
			// its temporary file failed before the worker could start.
			q.planErr = err
		}
	}
	c.job.syncTemp()
	return q.complete(c, r)
}

func (q *webPPipeline) take(item WebPItem) (*webPConversion, error) {
	if q.planErr != nil {
		return nil, q.planErr
	}
	if c := q.next; c != nil {
		q.writing.Wait()
		q.cancel()
		q.next = nil
		if c.job.tempErr != nil && stopWebPBatch(c.job.tempErr) {
			return c, nil
		}
		// A commit or trigger can invalidate a success OR repair the
		// metadata that caused a speculative failure. Recheck both.
		if err := q.refresh(q.packSession, q.paths); err != nil {
			c.job.tempErr = errors.Join(c.job.tempErr, err)
			return c, nil
		}
		if c.plannedWith == q.catalog {
			if c.job.tempErr == nil {
				c.job.tempErr = q.checkPrewrite(c)
			}
			return c, nil
		}
		if err := c.discard(q.paths); err != nil {
			return nil, err
		}
		lib, err := q.checkPaths(q.packSession, q.paths)
		if err != nil {
			return nil, err
		}
		if lib.Root() != q.lib.Root() {
			return nil, errors.New("目标书库已变化，请重新盘点。")
		}
		q.lib = lib
	}
	c, err := q.prepareConversion(item)
	if err != nil {
		return nil, err
	}
	c.write(context.Background())
	return c, nil
}

func (q *webPPipeline) checkPrewrite(c *webPConversion) error {
	dest, err := q.lib.Resolve(c.item.GID, c.item.Path)
	if err != nil || dest != c.old.file.dest || !c.old.file.unchanged() {
		return errors.New("盘点后 CBZ 已变化，请重新盘点。")
	}
	// Size and mtime can survive an in-place rewrite. On volumes
	// without trustworthy change times, check the actual ZIP.
	if !q.descriptions[dest].version.MatchesPath(dest) {
		return checkWebPFile(dest, c.item.checksum)
	}
	return nil
}

func (q *webPPipeline) discard() error {
	if q.next == nil {
		return nil
	}
	q.cancel()
	q.writing.Wait()
	return q.next.discard(q.paths)
}

func (c *webPConversion) discard(p Paths) error {
	return errors.Join(c.job.closeTemp(), c.job.close(p))
}
