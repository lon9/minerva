package kubeclient

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DefaultPageSize is the page size periodic scans use so that no single LIST
// reads a whole kind of a large cluster in one response.
const DefaultPageSize int64 = 500

// cacheContinueSentinel is the Continue token controller-runtime's informer
// cache puts on a list it served whole. It is not a token the API server
// understands (the cache rejects it as a Continue option), so it means "done".
const cacheContinueSentinel = "continue-not-supported"

// EachPage lists a kind in pages of pageSize and calls visit after each page,
// with list holding only that page's items. visit must finish with the items
// before returning, because the next page replaces them. It stops at the first
// error from the API server or from visit.
//
// Limit and Continue are honoured by a direct client. A cache-backed client
// serves the whole list from memory in one page (marking it with
// cacheContinueSentinel), which is also correct.
func EachPage(ctx context.Context, r client.Reader, list client.ObjectList, pageSize int64, visit func() error, opts ...client.ListOption) error {
	if pageSize <= 0 {
		pageSize = DefaultPageSize
	}
	cont := ""
	for {
		pageOpts := append(append([]client.ListOption(nil), opts...), client.Limit(pageSize), client.Continue(cont))
		if err := meta.SetList(list, nil); err != nil {
			return fmt.Errorf("reset list: %w", err)
		}
		if err := r.List(ctx, list, pageOpts...); err != nil {
			return err
		}
		if err := visit(); err != nil {
			return err
		}
		cont = list.GetContinue()
		if cont == "" || cont == cacheContinueSentinel {
			return nil
		}
	}
}

// ListPaged lists a kind page by page and leaves every item in list, for scans
// that must see the whole kind at once. Each request is still bounded by
// DefaultPageSize; only the caller holds the full result.
func ListPaged(ctx context.Context, r client.Reader, list client.ObjectList, opts ...client.ListOption) error {
	var all []runtime.Object
	err := EachPage(ctx, r, list, DefaultPageSize, func() error {
		items, err := meta.ExtractList(list)
		if err != nil {
			return err
		}
		all = append(all, items...)
		return nil
	}, opts...)
	if err != nil {
		return err
	}
	return meta.SetList(list, all)
}
