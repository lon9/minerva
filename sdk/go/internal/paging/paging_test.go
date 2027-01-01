package paging_test

import (
	"errors"
	"testing"

	"github.com/lon9/minerva/sdk/go/internal/paging"
)

func TestAll_SinglePageYieldsAllItemsInOrder(t *testing.T) {
	// Arrange
	fetch := func(pageToken string) ([]string, string, error) {
		if pageToken != "" {
			t.Fatalf("fetch called with unexpected pageToken %q", pageToken)
		}
		return []string{"a", "b", "c"}, "", nil
	}

	// Act
	var got []string
	for item, err := range paging.All(fetch) {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got = append(got, item)
	}

	// Assert
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestAll_FollowsNextPageTokenAcrossMultiplePages(t *testing.T) {
	// Arrange
	pages := map[string][]string{
		"":      {"a", "b"},
		"page2": {"c"},
	}
	nextTokens := map[string]string{
		"":      "page2",
		"page2": "",
	}
	var requestedTokens []string
	fetch := func(pageToken string) ([]string, string, error) {
		requestedTokens = append(requestedTokens, pageToken)
		return pages[pageToken], nextTokens[pageToken], nil
	}

	// Act
	var got []string
	for item, err := range paging.All(fetch) {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got = append(got, item)
	}

	// Assert
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	wantTokens := []string{"", "page2"}
	if len(requestedTokens) != len(wantTokens) {
		t.Fatalf("requestedTokens = %v, want %v", requestedTokens, wantTokens)
	}
	for i := range wantTokens {
		if requestedTokens[i] != wantTokens[i] {
			t.Errorf("requestedTokens[%d] = %q, want %q", i, requestedTokens[i], wantTokens[i])
		}
	}
}

func TestAll_YieldsErrorAndStopsOnFetchFailure(t *testing.T) {
	// Arrange
	wantErr := errors.New("boom")
	calls := 0
	fetch := func(pageToken string) ([]string, string, error) {
		calls++
		return nil, "", wantErr
	}

	// Act
	var gotErr error
	iterations := 0
	for _, err := range paging.All(fetch) {
		iterations++
		gotErr = err
	}

	// Assert
	if iterations != 1 {
		t.Fatalf("iterations = %d, want 1 (one error yield, then stop)", iterations)
	}
	if !errors.Is(gotErr, wantErr) {
		t.Errorf("gotErr = %v, want %v", gotErr, wantErr)
	}
	if calls != 1 {
		t.Errorf("fetch called %d times, want 1", calls)
	}
}

func TestAll_StopsFetchingFurtherPagesWhenConsumerBreaks(t *testing.T) {
	// Arrange
	pages := map[string][]string{
		"":      {"a", "b"},
		"page2": {"c"},
	}
	nextTokens := map[string]string{
		"":      "page2",
		"page2": "",
	}
	calls := 0
	fetch := func(pageToken string) ([]string, string, error) {
		calls++
		return pages[pageToken], nextTokens[pageToken], nil
	}

	// Act: consume only the first item, then break.
	var got []string
	for item, err := range paging.All(fetch) {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got = append(got, item)
		break
	}

	// Assert
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("got %v, want [\"a\"]", got)
	}
	if calls != 1 {
		t.Errorf("fetch called %d times after early break, want 1 (no second page fetched)", calls)
	}
}
