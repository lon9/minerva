package etag_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/etag"
)

func TestCheck(t *testing.T) {
	tests := map[string]struct {
		current, provided string
		want              error
	}{
		"an omitted etag is refused":      {current: "7", provided: "", want: etag.ErrRequired},
		"matching etag passes":            {current: "7", provided: "7"},
		"stale etag is a mismatch":        {current: "8", provided: "7", want: etag.ErrMismatch},
		"empty current never matches":     {current: "", provided: "7", want: etag.ErrMismatch},
		"both empty is still an omission": {want: etag.ErrRequired},
	}
	for label, tt := range tests {
		t.Run(label, func(t *testing.T) {
			// Act
			err := etag.Check(tt.current, tt.provided)

			// Assert
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestErrors_SayWhatToDoNext(t *testing.T) {
	require.Contains(t, etag.ErrRequired.Error(), "read the resource")
	require.Contains(t, etag.ErrMismatch.Error(), "read it again")
}

func TestFromTime_ChangesWithMicrosecondPrecision(t *testing.T) {
	// Arrange
	base := time.Date(2026, 11, 1, 12, 0, 0, 123456000, time.UTC)

	// Act / Assert
	require.Equal(t, etag.FromTime(base), etag.FromTime(base.In(time.FixedZone("x", 3600))))
	require.NotEqual(t, etag.FromTime(base), etag.FromTime(base.Add(time.Microsecond)))
	require.NotEmpty(t, etag.FromTime(time.Time{}))
}

func TestFromResourceVersion_IsOpaqueAndNonEmpty(t *testing.T) {
	require.Equal(t, etag.FromResourceVersion("12345"), etag.FromResourceVersion("12345"))
	require.NotEqual(t, etag.FromResourceVersion("12345"), etag.FromResourceVersion("12346"))
	require.Empty(t, etag.FromResourceVersion(""))
}

func TestFromContent_SameContentSameEtag(t *testing.T) {
	a := etag.FromContent("shop", []string{"x"}, map[string]string{"b": "2", "a": "1"}, true)
	b := etag.FromContent("shop", []string{"x"}, map[string]string{"a": "1", "b": "2"}, true)

	if a != b || a == "" {
		t.Errorf("FromContent = %q and %q, want equal and non-empty", a, b)
	}
}

func TestFromContent_AnyDifferenceChangesEtag(t *testing.T) {
	base := etag.FromContent("shop", []string{"x"}, true)
	others := []string{
		etag.FromContent("shop2", []string{"x"}, true),
		etag.FromContent("shop", []string{"x", "y"}, true),
		etag.FromContent("shop", []string{"x"}, false),
		// The same characters split differently between parts must differ.
		etag.FromContent("shopx", []string{}, true),
	}

	for i, got := range others {
		if got == base {
			t.Errorf("case %d: etag did not change", i)
		}
	}
}

// A value read back from a store may be nil where the written one was empty.
func TestFromContent_NilAndEmptyCollectionsAreEqual(t *testing.T) {
	var nilMap map[string]string
	var nilSlice []string
	var nilBytes []byte

	got := etag.FromContent(nilMap, nilSlice, nilBytes)
	want := etag.FromContent(map[string]string{}, []string{}, []byte{})

	if got != want {
		t.Errorf("etag.FromContent(nil...) = %q, want %q", got, want)
	}
}
