package routingrepo_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routing/dbtest"
	"github.com/lon9/minerva/db/routingrepo"
)

func TestBlockedHostnameRepository_BlockThenIsBlocked(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := routingrepo.NewBlockedHostnameRepository(dbtest.NewPostgres(t))

	// Act
	blocked, err := r.Block(ctx, "bad.example.com", "phishing")
	require.NoError(t, err)
	hit, err := r.IsBlocked(ctx, "bad.example.com")
	require.NoError(t, err)
	miss, err := r.IsBlocked(ctx, "good.example.com")
	require.NoError(t, err)
	subdomain, err := r.IsBlocked(ctx, "www.bad.example.com")
	require.NoError(t, err)

	// Assert
	require.Equal(t, "phishing", blocked.Reason)
	require.True(t, hit)
	require.False(t, miss)
	require.False(t, subdomain, "only exact matches are blocked")
}

func TestBlockedHostnameRepository_BlockIsIdempotentAndKeepsTheFirstReason(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := routingrepo.NewBlockedHostnameRepository(dbtest.NewPostgres(t))
	first, err := r.Block(ctx, "bad.example.com", "phishing")
	require.NoError(t, err)

	// Act
	again, err := r.Block(ctx, "bad.example.com", "other")

	// Assert
	require.NoError(t, err)
	require.Equal(t, first, again)
}

func TestBlockedHostnameRepository_UnblockRemovesTheEntryAndIsIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := routingrepo.NewBlockedHostnameRepository(dbtest.NewPostgres(t))
	_, err := r.Block(ctx, "bad.example.com", "phishing")
	require.NoError(t, err)

	// Act
	require.NoError(t, r.Unblock(ctx, "bad.example.com"))
	require.NoError(t, r.Unblock(ctx, "bad.example.com"))
	hit, err := r.IsBlocked(ctx, "bad.example.com")

	// Assert
	require.NoError(t, err)
	require.False(t, hit)
}

func TestBlockedHostnameRepository_ListPaginatesByHostname(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := routingrepo.NewBlockedHostnameRepository(dbtest.NewPostgres(t))
	for _, h := range []string{"c.example.com", "a.example.com", "b.example.com"} {
		_, err := r.Block(ctx, h, "x")
		require.NoError(t, err)
	}

	// Act
	page1, next, err := r.List(ctx, 2, "")
	require.NoError(t, err)
	page2, next2, err := r.List(ctx, 2, next)
	require.NoError(t, err)

	// Assert
	require.Len(t, page1, 2)
	require.Equal(t, "a.example.com", page1[0].Hostname)
	require.Equal(t, "b.example.com", page1[1].Hostname)
	require.Len(t, page2, 1)
	require.Equal(t, "c.example.com", page2[0].Hostname)
	require.Empty(t, next2)
}
