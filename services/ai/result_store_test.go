package ai_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
	"github.com/valkey-io/valkey-go"

	"github.com/lon9/minerva/services/ai"
)

func TestValkeyResultStore(t *testing.T) {
	server := miniredis.RunT(t)
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{server.Addr()}, DisableCache: true, ForceSingleClient: true})
	require.NoError(t, err)
	t.Cleanup(client.Close)
	store := ai.NewValkeyResultStore(client)
	ctx := context.Background()

	_, found, err := store.Get(ctx, "r1")
	require.NoError(t, err)
	require.False(t, found)

	require.NoError(t, store.Put(ctx, "r1", []byte{0, 1, 2}, time.Minute))
	got, found, err := store.Get(ctx, "r1")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []byte{0, 1, 2}, got)
	// The key is in the namespace ai-admin's ACL user may touch.
	require.Equal(t, time.Minute, server.TTL("ai:run_result:r1"))

	server.FastForward(2 * time.Minute)
	_, found, err = store.Get(ctx, "r1")
	require.NoError(t, err)
	require.False(t, found)
}
