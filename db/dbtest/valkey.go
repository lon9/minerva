package dbtest

import (
	"context"
	"testing"

	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeycompat"

	tcvalkey "github.com/testcontainers/testcontainers-go/modules/valkey"
)

// NewValkey starts a disposable Valkey container and returns a client
// connected to it (ADR-0032). The container and client are torn down
// automatically via t.Cleanup.
func NewValkey(t *testing.T) valkeycompat.Cmdable {
	t.Helper()
	ctx := context.Background()

	container, err := tcvalkey.Run(ctx, "valkey/valkey:9-alpine")
	if err != nil {
		t.Fatalf("dbtest: start valkey container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("dbtest: terminate valkey container: %v", err)
		}
	})

	uri, err := container.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("dbtest: connection string: %v", err)
	}

	opts, err := valkey.ParseURL(uri)
	if err != nil {
		t.Fatalf("dbtest: parse valkey url: %v", err)
	}

	rawClient, err := valkey.NewClient(opts)
	if err != nil {
		t.Fatalf("dbtest: new valkey client: %v", err)
	}
	t.Cleanup(rawClient.Close)

	return valkeycompat.NewAdapter(rawClient)
}
