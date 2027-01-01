package notification

import (
	"context"
	"slices"
	"sync"
)

// The events of one claimed batch mostly belong to few Projects (many Builds
// finishing, a Project being deleted), so their recipients are resolved once
// per batch. A memo lives only as long as its batch: there is no cache that
// keeps a removed member receiving notifications afterwards.

type resolutionMemoKey struct{}

type resolutionMemo struct {
	mu      sync.Mutex
	entries map[[2]string]*resolution
}

type resolution struct {
	once       sync.Once
	recipients []string
	err        error
}

func withResolutionMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, resolutionMemoKey{}, &resolutionMemo{entries: map[[2]string]*resolution{}})
}

// memoize returns the batch's result for key, calling resolve once. Without a
// memo in ctx it just calls resolve. A failure is not kept, so a later event of
// the batch tries again.
func memoize(ctx context.Context, key [2]string, resolve func() ([]string, error)) ([]string, error) {
	memo, ok := ctx.Value(resolutionMemoKey{}).(*resolutionMemo)
	if !ok {
		return resolve()
	}
	memo.mu.Lock()
	entry := memo.entries[key]
	if entry == nil {
		entry = &resolution{}
		memo.entries[key] = entry
	}
	memo.mu.Unlock()

	entry.once.Do(func() {
		entry.recipients, entry.err = resolve()
		if entry.err != nil {
			memo.mu.Lock()
			delete(memo.entries, key)
			memo.mu.Unlock()
		}
	})
	return slices.Clone(entry.recipients), entry.err
}
