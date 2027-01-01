package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
)

const cellSecretNS = "paas-storage"

type cellFixture struct {
	t       *testing.T
	c       client.Client
	now     time.Time
	builds  int
	clients *storage.CellClients
}

func newCellFixture(t *testing.T) *cellFixture {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	f := &cellFixture{t: t, c: fake.NewClientBuilder().WithScheme(scheme).Build(), now: reconcileNow}
	build := func(spec paasv1beta1.StorageCellSpec, secret map[string][]byte) (storage.CellClient, error) {
		f.builds++
		if len(secret[storage.CellSecretKeyS3AccessKey]) == 0 {
			return storage.CellClient{}, errors.New("missing access key")
		}
		return storage.CellClient{
			Backend:          &fakeBackend{},
			PublicS3Endpoint: spec.PublicS3Endpoint + "|" + string(secret[storage.CellSecretKeyS3AccessKey]),
		}, nil
	}
	f.clients = storage.NewCellClients(f.c, f.c, build,
		storage.WithCellClock(func() time.Time { return f.now }))
	return f
}

func (f *cellFixture) putCell(name, publicEndpoint string) {
	f.t.Helper()
	ctx := context.Background()
	cell := storageCell(name, 1)
	cell.Spec.PublicS3Endpoint = publicEndpoint
	cell.Spec.CredentialsSecretRef = paasv1beta1.StorageCellSecretRef{Name: name + "-creds", Namespace: cellSecretNS}
	var cur paasv1beta1.StorageCell
	if err := f.c.Get(ctx, client.ObjectKey{Name: name}, &cur); err == nil {
		cur.Spec = cell.Spec
		require.NoError(f.t, f.c.Update(ctx, &cur))
		return
	}
	require.NoError(f.t, f.c.Create(ctx, cell))
}

func (f *cellFixture) putSecret(cell, accessKey string) {
	f.t.Helper()
	ctx := context.Background()
	data := map[string][]byte{storage.CellSecretKeyS3AccessKey: []byte(accessKey)}
	var cur corev1.Secret
	key := client.ObjectKey{Namespace: cellSecretNS, Name: cell + "-creds"}
	if err := f.c.Get(ctx, key, &cur); err == nil {
		cur.Data = data
		require.NoError(f.t, f.c.Update(ctx, &cur))
		return
	}
	require.NoError(f.t, f.c.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name}, Data: data,
	}))
}

func TestCellClients_buildsClientFromCellSpecAndSecret(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("default", "https://s3.example")
	f.putSecret("default", "AK1")

	got, err := f.clients.Get(context.Background(), "default")

	require.NoError(t, err)
	require.Equal(t, "https://s3.example|AK1", got.PublicS3Endpoint)
}

func TestCellClients_unknownCellIsCellNotFound(t *testing.T) {
	f := newCellFixture(t)

	_, err := f.clients.Get(context.Background(), "missing")

	require.ErrorIs(t, err, storage.ErrCellNotFound)
}

func TestCellClients_reusesClientWhileNothingChanged(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("default", "https://s3.example")
	f.putSecret("default", "AK1")

	_, err := f.clients.Get(context.Background(), "default")
	require.NoError(t, err)
	_, err = f.clients.Get(context.Background(), "default")
	require.NoError(t, err)

	require.Equal(t, 1, f.builds)
}

func TestCellClients_rebuildsWhenCellSpecChanges(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("default", "https://old.example")
	f.putSecret("default", "AK1")
	_, err := f.clients.Get(context.Background(), "default")
	require.NoError(t, err)

	f.putCell("default", "https://new.example")
	got, err := f.clients.Get(context.Background(), "default")

	require.NoError(t, err)
	require.Equal(t, "https://new.example|AK1", got.PublicS3Endpoint)
	require.Equal(t, 2, f.builds)
}

func TestCellClients_picksUpRotatedSecretAfterRecheckInterval(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("default", "https://s3.example")
	f.putSecret("default", "AK1")
	_, err := f.clients.Get(context.Background(), "default")
	require.NoError(t, err)

	f.putSecret("default", "AK2")
	stale, err := f.clients.Get(context.Background(), "default")
	require.NoError(t, err)
	require.Equal(t, "https://s3.example|AK1", stale.PublicS3Endpoint, "within the interval the cached client is kept")

	f.now = f.now.Add(storage.DefaultCellSecretRecheck + time.Second)
	fresh, err := f.clients.Get(context.Background(), "default")

	require.NoError(t, err)
	require.Equal(t, "https://s3.example|AK2", fresh.PublicS3Endpoint)
}

func TestCellClients_removedCellStopsResolving(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("default", "https://s3.example")
	f.putSecret("default", "AK1")
	_, err := f.clients.Get(context.Background(), "default")
	require.NoError(t, err)

	var cell paasv1beta1.StorageCell
	require.NoError(t, f.c.Get(context.Background(), client.ObjectKey{Name: "default"}, &cell))
	require.NoError(t, f.c.Delete(context.Background(), &cell))
	_, err = f.clients.Get(context.Background(), "default")

	require.ErrorIs(t, err, storage.ErrCellNotFound)
}

func TestCellClients_missingSecretIsAnErrorNotCellNotFound(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("default", "https://s3.example")

	_, err := f.clients.Get(context.Background(), "default")

	require.Error(t, err)
	require.NotErrorIs(t, err, storage.ErrCellNotFound)
}

func TestCellClients_oneCellFailingDoesNotAffectAnother(t *testing.T) {
	f := newCellFixture(t)
	f.putCell("a", "https://a.example") // no secret: a cannot be built
	f.putCell("b", "https://b.example")
	f.putSecret("b", "BK")

	_, errA := f.clients.Get(context.Background(), "a")
	gotB, errB := f.clients.Get(context.Background(), "b")

	require.Error(t, errA)
	require.NoError(t, errB)
	require.Equal(t, "https://b.example|BK", gotB.PublicS3Endpoint)
}
