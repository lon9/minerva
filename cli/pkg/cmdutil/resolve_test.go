package cmdutil

import (
	"errors"
	"iter"
	"strings"
	"testing"
)

type fakeRes struct{ id, name string }

func seqOf(items []fakeRes, err error) iter.Seq2[fakeRes, error] {
	return func(yield func(fakeRes, error) bool) {
		for _, it := range items {
			if !yield(it, nil) {
				return
			}
		}
		if err != nil {
			yield(fakeRes{}, err)
		}
	}
}

func TestResolveRef(t *testing.T) {
	const uuidRef = "0b0f8a3e-6c7d-4a52-9d57-3f1c2f6a9b11"
	items := []fakeRes{{"id-1", "web"}, {"id-2", "api"}, {"id-3", "api"}}

	tests := []struct {
		name    string
		ref     string
		items   []fakeRes
		listErr error
		want    string
		wantErr string
	}{
		{name: "returns a UUID as is without listing", ref: uuidRef, listErr: errors.New("must not list"), want: uuidRef},
		{name: "resolves a name to its id", ref: "web", items: items, want: "id-1"},
		{name: "accepts an id that is not a UUID", ref: "id-2", items: items, want: "id-2"},
		{name: "reports a missing name", ref: "nope", items: items, wantErr: `no Application named "nope"`},
		{name: "reports an ambiguous name", ref: "api", items: items, wantErr: `more than one Application is named "api"`},
		{name: "surfaces a list failure", ref: "web", listErr: errors.New("boom"), wantErr: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			list := func() iter.Seq2[fakeRes, error] { return seqOf(tt.items, tt.listErr) }

			// Act
			got, err := ResolveRef("Application", tt.ref, list,
				func(r fakeRes) string { return r.id }, func(r fakeRes) string { return r.name })

			// Assert
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
