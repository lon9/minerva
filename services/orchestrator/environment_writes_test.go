package orchestrator

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// writeCounter wraps a client and counts every mutating call (SCALE-021).
type writeCounter struct {
	client.Client
	writes *atomic.Int64
}

func (w writeCounter) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	w.writes.Add(1)
	return w.Client.Create(ctx, obj, opts...)
}

func (w writeCounter) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	w.writes.Add(1)
	return w.Client.Update(ctx, obj, opts...)
}

func (w writeCounter) Patch(ctx context.Context, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
	w.writes.Add(1)
	return w.Client.Patch(ctx, obj, p, opts...)
}

func (w writeCounter) Status() client.SubResourceWriter {
	return statusCounter{w.Client.Status(), w.writes}
}

type statusCounter struct {
	client.SubResourceWriter
	writes *atomic.Int64
}

func (s statusCounter) Update(ctx context.Context, obj client.Object, opts ...client.SubResourceUpdateOption) error {
	s.writes.Add(1)
	return s.SubResourceWriter.Update(ctx, obj, opts...)
}

func TestEnvironmentReconciler_writesNothingWhenNothingChanged(t *testing.T) {
	c := startEnvtest(t)
	env := createEnv(t, c, "e-idle", "p1")
	require.NoError(t, reconcileEnv(t, c, env)) // finalizer
	require.NoError(t, reconcileEnv(t, c, env)) // creates everything
	require.NoError(t, reconcileEnv(t, c, env)) // settles

	var writes atomic.Int64
	r := &EnvironmentReconciler{Client: writeCounter{c, &writes}, Config: validConfig()}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Name: env.Name})
	require.NoError(t, err)

	require.Zero(t, writes.Load(), "an unchanged Environment must not be written to the apiserver")
}
