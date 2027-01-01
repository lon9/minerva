package cmdutil

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRetryOnStale(t *testing.T) {
	stale := status.Error(codes.Aborted, "etag mismatch")
	other := errors.New("boom")
	tests := map[string]struct {
		results   []error
		wantCalls int
		wantErr   error
	}{
		"success is not repeated":        {results: []error{nil}, wantCalls: 1},
		"a stale etag is read again":     {results: []error{stale, nil}, wantCalls: 2},
		"another failure is returned":    {results: []error{other}, wantCalls: 1, wantErr: other},
		"a resource that keeps changing": {results: []error{stale, stale, stale, stale, stale, nil}, wantCalls: staleAttempts, wantErr: stale},
	}
	for label, tt := range tests {
		t.Run(label, func(t *testing.T) {
			// Arrange
			calls := 0

			// Act
			err := RetryOnStale(context.Background(), func() error {
				calls++
				return tt.results[calls-1]
			})

			// Assert
			require.Equal(t, tt.wantCalls, calls)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestRetryOnStale_StopsWhenTheContextEnds(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0

	// Act
	err := RetryOnStale(ctx, func() error {
		calls++
		return status.Error(codes.Aborted, "etag mismatch")
	})

	// Assert
	require.Equal(t, 1, calls)
	require.Equal(t, codes.Aborted, status.Code(err))
}
