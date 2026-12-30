package library

import (
	"crypto/rand"
	"errors"
)

// Shelf is the read-only view of one open workspace and target. It owns no
// transport, device sessions, pagination or history. It is not a Wails service.
type Shelf struct {
	books *Service
	scope viewerScope
}

// ShelfFilter combines a title or tag substring with all selected exact tags.
// Each condition can be satisfied by a different chapter in the same series.
type ShelfFilter struct {
	Query string
	Tags  []ShelfTagKey
}

type ShelfCatalog struct {
	Groups []ShelfGroup `json:"groups"`
	Cards  []ShelfCard  `json:"cards"`
}

// The authenticated adapter supplies its own persistent library identity.
// Its scope is validated by ServeHTTP before dispatch and again before reply.
func (v *Viewer) shelf(scope viewerScope) *Shelf {
	return &Shelf{books: v.books, scope: scope}
}

// OpenShelf needs neither a running server nor Viewer settings. Local path
// references are opaque and valid only for this handle. Reopen after switching
// workspace or target, even if the new library contains the same card IDs.
func OpenShelf(books *Service) (*Shelf, error) {
	s := &Shelf{books: books}
	s.scope = s.localScope(rand.Text())
	if s.scope.WorkspaceID == "" {
		return nil, errors.New(noLibrary.Message)
	}
	return s, nil
}

func (s *Shelf) localScope(secret string) viewerScope {
	books := s.books
	books.mu.RLock()
	defer books.mu.RUnlock()
	if books.stopping || books.path == "" {
		return viewerScope{}
	}
	_, dbKey := viewerLocation(books.path, false, books.identity)
	root, targetKey := viewerLocation(books.current.Kavita, true, nil)
	return viewerScope{
		ViewerLibrary: ViewerLibrary{WorkspaceID: dbKey, TargetID: targetKey, ReadOnly: books.identity == nil},
		root:          root, generation: books.viewerGeneration, secret: secret,
	}
}

// A switch can occur after the database snapshot closes, while checking a
// registered archive. Discard any such result before returning it to the UI.
func localShelfRead[T any](s *Shelf, read func() (T, *viewerError)) (T, error) {
	var zero T
	if s.scope != s.localScope(s.scope.secret) {
		return zero, errors.New(changedLibrary.Message)
	}
	result, problem := read()
	if s.scope != s.localScope(s.scope.secret) {
		return zero, errors.New(changedLibrary.Message)
	}
	if problem != nil {
		return zero, errors.New(problem.Message)
	}
	return result, nil
}

// List returns complete series, including unregistered members. Its readable
// flag is a hint. It does not grant access to any book or source path.
func (s *Shelf) List(filter ShelfFilter) (*ShelfCatalog, error) {
	return localShelfRead(s, func() (*ShelfCatalog, *viewerError) {
		result, _, problem := s.list(filter)
		return result, problem
	})
}

// Detail includes structured metadata and checks the registered CBZ for each
// member. When no publisher is registered, pin the writer during that check.
func (s *Shelf) Detail(cardID string) (*ShelfCard, error) {
	return localShelfRead(s, func() (*ShelfCard, *viewerError) {
		publisher := s.books.viewer.Load()
		if publisher == nil {
			if err := s.books.reserveWriter(); err != nil {
				return nil, busyViewer
			}
			defer s.books.writer.Unlock()
		}
		return s.detail(cardID, shelfFull, publisher)
	})
}

// Tags suggests currently attached tags. Use the returned ShelfTagKey as-is
// when filtering, including the optional digest of an illustrated name.
func (s *Shelf) Tags(query string) ([]ShelfTag, error) {
	return localShelfRead(s, func() ([]ShelfTag, *viewerError) { return s.tags(query) })
}
