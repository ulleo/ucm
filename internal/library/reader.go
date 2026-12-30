package library

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/ulleo/ucm/internal/local"
	"github.com/ulleo/ucm/internal/pagecodec"
)

// Book pins the page order and a single edition for one reading session.
// It does not retain the working database, or require a desktop window.
type Book struct {
	Title  string `json:"title"`
	Source string `json:"source"`
	Total  int    `json:"total"`

	mu     sync.RWMutex
	pages  *local.Pages
	closer io.Closer
}

// OpenBook chooses an edition once. If a page is unreadable, keep its place
// instead of silently substituting a page from a possibly different edition.
func OpenBook(s *Service, gid string) (*Book, error) {
	loc, err := imageLocationFor(s, gid)
	if err != nil {
		return nil, errors.New("无法读取漫画资料，请刷新详情后重试。")
	}
	if loc.source.Root != "" {
		pages, err := local.OpenPages(loc.source, loc.record)
		if err == nil {
			if pages.Len() != 0 {
				return &Book{Title: loc.title, Source: "原件", Total: pages.Len(), pages: pages, closer: pages}, nil
			}
			pages.Close()
		}
	}
	if f, z := loc.openArchive(gid); f != nil {
		pages := local.ArchivePages(z)
		if pages.Len() != 0 {
			return &Book{Title: loc.title, Source: "已打包 CBZ", Total: pages.Len(), pages: pages, closer: f}, nil
		}
		f.Close()
	}
	return nil, errors.New("找不到可浏览的图片，请检查漫画原件或上次打包的 CBZ。")
}

// Page returns a display image for a one-based page number. Bound memory
// across covers, rapid page turns and speculative adjacent-page requests.
func (b *Book) Page(ctx context.Context, number int, play bool) (*pagecodec.Display, error) {
	if number < 1 || number > b.Total {
		return nil, errors.New("页码超出范围")
	}
	select {
	case imageSlots <- struct{}{}:
		defer func() { <-imageSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.RLock()
	if b.pages == nil {
		b.mu.RUnlock()
		return nil, errors.New("漫画已关闭")
	}
	data, err := b.pages.Read(number-1, int64(pagecodec.MaxBytes))
	b.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := pagecodec.Preview(data, pagecodec.ReaderSide, 92, play)
	if result == nil {
		return nil, errors.New("图片损坏、过大或格式不受支持")
	}
	return result, nil
}

func (b *Book) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pages == nil {
		return nil
	}
	b.pages = nil
	return b.closer.Close()
}

// OnLibrarySwitch registers a desktop notification before the service starts.
// The callback runs under the library write lock and must not query the service.
func OnLibrarySwitch(s *Service, notify func()) {
	s.onLibrarySwitch = notify
}
