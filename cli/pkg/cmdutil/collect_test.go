package cmdutil_test

import (
	"errors"
	"iter"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func seqOf(items []int, failAfter int, failErr error) iter.Seq2[int, error] {
	return func(yield func(int, error) bool) {
		for i, item := range items {
			if failAfter >= 0 && i == failAfter {
				yield(0, failErr)
				return
			}
			if !yield(item, nil) {
				return
			}
		}
	}
}

func TestCollect_NoLimitReturnsEverything(t *testing.T) {
	// Arrange
	seq := seqOf([]int{1, 2, 3}, -1, nil)

	// Act
	got, err := cmdutil.Collect(seq, 0)

	// Assert
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("Collect() = %v, want 3 items", got)
	}
}

func TestCollect_LimitStopsEarly(t *testing.T) {
	// Arrange
	seq := seqOf([]int{1, 2, 3, 4, 5}, -1, nil)

	// Act
	got, err := cmdutil.Collect(seq, 2)

	// Assert
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("Collect(limit=2) = %v, want 2 items", got)
	}
}

func TestCollect_PropagatesIterationError(t *testing.T) {
	// Arrange
	wantErr := errors.New("boom")
	seq := seqOf([]int{1, 2}, 1, wantErr)

	// Act
	_, err := cmdutil.Collect(seq, 0)

	// Assert
	if !errors.Is(err, wantErr) {
		t.Errorf("Collect() error = %v, want %v", err, wantErr)
	}
}
