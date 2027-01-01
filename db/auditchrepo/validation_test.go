package auditchrepo

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// These tests need no ClickHouse: every case is rejected before the
// connection is touched (the repository is built with a nil connection, so a
// query attempt would panic).

func TestClampPageSize(t *testing.T) {
	cases := []struct {
		name string
		in   int
		want int
	}{
		{"zero uses the default", 0, DefaultPageSize},
		{"negative uses the default", -5, DefaultPageSize},
		{"within range is kept", 7, 7},
		{"the maximum is kept", MaxPageSize, MaxPageSize},
		{"above the maximum is capped", MaxPageSize + 1, MaxPageSize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := clampPageSize(tc.in)

			// Assert
			if got != tc.want {
				t.Fatalf("clampPageSize(%d) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestListRejectsAMalformedCursorBeforeQuerying(t *testing.T) {
	// Arrange
	repo := NewEventRepository(nil)
	filter := ListFilter{
		ProjectID: "proj-1",
		Cursor:    &Cursor{OccurredAt: time.Now(), ID: "not-26-characters"},
	}

	// Act
	_, err := repo.List(context.Background(), filter)

	// Assert
	if !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("err = %v, want ErrInvalidCursor", err)
	}
}

func TestBuildListQueryNeverPutsCallerValuesInTheSQLText(t *testing.T) {
	// Arrange: values that would break out of a string literal if they were
	// concatenated instead of bound as server-side parameters.
	hostile := "x' OR 1=1 --"
	filter := ListFilter{
		ProjectID: hostile, ActorID: hostile, ActorType: hostile, Action: hostile,
		ResourceType: hostile, ResourceID: hostile, Outcome: hostile,
		From: time.Now().Add(-time.Hour), To: time.Now(),
		Cursor: &Cursor{OccurredAt: time.Now(), ID: strings.Repeat("0", eventIDLength)},
	}

	// Act
	query, args := buildListQuery(filter, DefaultPageSize+1)

	// Assert
	if strings.Contains(query, hostile) || strings.Contains(query, "OR 1=1") {
		t.Fatalf("query text contains a caller value: %s", query)
	}
	if len(args) != 11 { // project_id, from, to, 6 string filters, cursor time and id
		t.Fatalf("len(args) = %d, want 11", len(args))
	}
}
