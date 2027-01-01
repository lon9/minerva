package kubeclient

import (
	"context"
	"errors"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// pagingReader serves a fixed set of ConfigMaps in pages of whatever Limit the
// caller asks for, like an API server does, and records every request.
type pagingReader struct {
	client.Reader
	items    []corev1.ConfigMap
	limits   []int64
	failAt   int
	requests int
}

func (p *pagingReader) List(_ context.Context, list client.ObjectList, opts ...client.ListOption) error {
	lo := &client.ListOptions{}
	lo.ApplyOptions(opts)
	p.requests++
	if p.failAt > 0 && p.requests == p.failAt {
		return errors.New("boom")
	}
	p.limits = append(p.limits, lo.Limit)
	start := 0
	if lo.Continue != "" {
		_, _ = fmt.Sscanf(lo.Continue, "tok-%d", &start)
	}
	end := len(p.items)
	cont := ""
	if lo.Limit > 0 && start+int(lo.Limit) < end {
		end = start + int(lo.Limit)
		cont = fmt.Sprintf("tok-%d", end)
	}
	cm := list.(*corev1.ConfigMapList)
	cm.Items = append([]corev1.ConfigMap(nil), p.items[start:end]...)
	cm.Continue = cont
	return nil
}

func makeItems(n int) []corev1.ConfigMap {
	out := make([]corev1.ConfigMap, n)
	for i := range out {
		out[i] = corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("cm-%d", i)}}
	}
	return out
}

func TestEachPage_VisitsEveryItemOncePageByPage(t *testing.T) {
	// Arrange
	r := &pagingReader{items: makeItems(7)}
	var list corev1.ConfigMapList
	var seen []string
	pages := 0

	// Act
	err := EachPage(context.Background(), r, &list, 3, func() error {
		pages++
		for _, it := range list.Items {
			seen = append(seen, it.Name)
		}
		return nil
	})

	// Assert
	if err != nil {
		t.Fatalf("EachPage: %v", err)
	}
	if len(seen) != 7 || pages != 3 {
		t.Fatalf("seen %d items in %d pages, want 7 in 3: %v", len(seen), pages, seen)
	}
	for i, name := range seen {
		if name != fmt.Sprintf("cm-%d", i) {
			t.Fatalf("item %d = %s, duplicated or out of order", i, name)
		}
	}
	for _, l := range r.limits {
		if l != 3 {
			t.Fatalf("every request must carry the page size, got limits %v", r.limits)
		}
	}
}

func TestEachPage_StopsAtTheFirstErrorWithoutVisitingTheRest(t *testing.T) {
	r := &pagingReader{items: makeItems(7), failAt: 2}
	var list corev1.ConfigMapList
	pages := 0

	err := EachPage(context.Background(), r, &list, 3, func() error { pages++; return nil })

	if err == nil {
		t.Fatal("a failed page must fail the whole scan")
	}
	if pages != 1 {
		t.Fatalf("visited %d pages before the failure, want 1", pages)
	}
}

func TestEachPage_StopsWhenTheVisitorFails(t *testing.T) {
	r := &pagingReader{items: makeItems(7)}
	var list corev1.ConfigMapList
	want := errors.New("stop")

	err := EachPage(context.Background(), r, &list, 3, func() error { return want })

	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want the visitor's error", err)
	}
	if r.requests != 1 {
		t.Fatalf("made %d requests after the visitor failed, want 1", r.requests)
	}
}

func TestListPaged_ReturnsEveryItemAcrossPages(t *testing.T) {
	r := &pagingReader{items: makeItems(DefaultPageSizeForTest + 5)}
	var list corev1.ConfigMapList

	err := ListPaged(context.Background(), r, &list)

	if err != nil {
		t.Fatalf("ListPaged: %v", err)
	}
	if len(list.Items) != DefaultPageSizeForTest+5 || r.requests != 2 {
		t.Fatalf("got %d items in %d requests, want %d in 2", len(list.Items), r.requests, DefaultPageSizeForTest+5)
	}
}

const DefaultPageSizeForTest = int(DefaultPageSize)

// cacheReader behaves like controller-runtime's informer cache: it serves the
// whole list at once, rejects a Continue, and marks the result with a sentinel
// continue token instead of an empty one.
type cacheReader struct {
	client.Reader
	items []corev1.ConfigMap
}

func (c *cacheReader) List(_ context.Context, list client.ObjectList, opts ...client.ListOption) error {
	lo := &client.ListOptions{}
	lo.ApplyOptions(opts)
	if lo.Continue != "" {
		return errors.New("continue list option is not supported by the cache")
	}
	cm := list.(*corev1.ConfigMapList)
	cm.Items = append([]corev1.ConfigMap(nil), c.items...)
	cm.Continue = "continue-not-supported"
	return nil
}

func TestEachPage_ReadsACacheBackedReaderInOnePage(t *testing.T) {
	// Arrange
	r := &cacheReader{items: makeItems(5)}
	var list corev1.ConfigMapList
	seen, pages := 0, 0

	// Act
	err := EachPage(context.Background(), r, &list, 2, func() error {
		pages++
		seen += len(list.Items)
		return nil
	})

	// Assert
	if err != nil {
		t.Fatalf("EachPage over a cache: %v", err)
	}
	if seen != 5 || pages != 1 {
		t.Fatalf("seen %d items in %d pages, want 5 in 1", seen, pages)
	}
}
