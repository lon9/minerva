// Package paging converts token-based List RPC pagination into a lazy
// iterator, so sdk/go service wrapper packages (docs/design/cli-sdk-design.md 8.1
// 章) never make callers handle page_token/page_size by hand.
package paging

import "iter"

// Fetch retrieves one page starting at pageToken (empty for the first
// page). nextPageToken is empty when there are no more pages, mirroring the
// page_token/next_page_token convention used by every List* RPC in
// proto/paas/**/*.proto.
type Fetch[T any] func(pageToken string) (items []T, nextPageToken string, err error)

// All lazily walks every page fetch produces, yielding one item at a time.
// It stops immediately after yielding the first error, and stops fetching
// further pages as soon as the consumer stops ranging (e.g. via break).
func All[T any](fetch Fetch[T]) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		pageToken := ""
		for {
			items, nextPageToken, err := fetch(pageToken)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, item := range items {
				if !yield(item, nil) {
					return
				}
			}
			if nextPageToken == "" {
				return
			}
			pageToken = nextPageToken
		}
	}
}
