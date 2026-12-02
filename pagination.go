package prontuno

import (
	"context"
	"fmt"
	"iter"
)

// DefaultMaxPages is the most pages a ListAll iterator reads unless MaxPages is set.
const DefaultMaxPages = 1000

// CursorPagination describes where a page sits in a list.
type CursorPagination struct {
	Limit      int     `json:"limit"`
	HasMore    bool    `json:"has_more"`
	NextCursor *string `json:"next_cursor"`
}

// ListResponse is one page of a list.
type ListResponse[T any] struct {
	Data       []T              `json:"data"`
	Pagination CursorPagination `json:"pagination"`
}

// ListParams are the paging parameters shared by every list method.
type ListParams struct {
	// Limit is the page size (1-100). Zero uses the API default.
	Limit int
	// Cursor is the next_cursor from a previous page.
	Cursor string
	// MaxPages bounds how many pages ListAll reads (default 1000). List ignores it.
	MaxPages int
}

type paginationGuard struct {
	maxPages int
	pages    int
	seen     map[string]struct{}
}

func newPaginationGuard(maxPages int, initialCursor string) (*paginationGuard, error) {
	if maxPages == 0 {
		maxPages = DefaultMaxPages
	}
	if maxPages < 0 {
		return nil, configError("maxPages must be a positive integer")
	}
	g := &paginationGuard{maxPages: maxPages, seen: map[string]struct{}{}}
	if initialCursor != "" {
		g.seen[initialCursor] = struct{}{}
	}
	return g, nil
}

// next returns the cursor for the following page, or "" when there are no more pages.
func (g *paginationGuard) next(p CursorPagination) (string, error) {
	g.pages++
	if !p.HasMore {
		return "", nil
	}
	if g.pages >= g.maxPages {
		return "", &ConnectionError{Message: fmt.Sprintf("Prontuno API pagination exceeded the maximum of %d pages", g.maxPages)}
	}
	if p.NextCursor == nil || *p.NextCursor == "" {
		return "", &ConnectionError{Message: "Prontuno API pagination indicated more results without a next cursor"}
	}
	cursor := *p.NextCursor
	if _, ok := g.seen[cursor]; ok {
		return "", &ConnectionError{Message: "Prontuno API returned a repeated pagination cursor"}
	}
	g.seen[cursor] = struct{}{}
	return cursor, nil
}

// listAll iterates every item across pages. An error is yielded once, with the zero
// value, and ends the iteration.
func listAll[T any](ctx context.Context, maxPages int, cursor string, fetch func(ctx context.Context, cursor string) (*ListResponse[T], error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		guard, err := newPaginationGuard(maxPages, cursor)
		if err != nil {
			yield(zero, err)
			return
		}
		for {
			page, err := fetch(ctx, cursor)
			if err != nil {
				yield(zero, err)
				return
			}
			for _, item := range page.Data {
				if !yield(item, nil) {
					return
				}
			}
			next, err := guard.next(page.Pagination)
			if err != nil {
				yield(zero, err)
				return
			}
			if next == "" {
				return
			}
			cursor = next
		}
	}
}
