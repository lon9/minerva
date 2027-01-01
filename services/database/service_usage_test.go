package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/database"
)

type fakeUsageSource struct {
	sample *database.UsageSample
	err    error

	calls                    int
	cluster, namespace, dbID string
}

func (f *fakeUsageSource) DatabaseUsage(_ context.Context, cluster, namespace, databaseID string) (*database.UsageSample, error) {
	f.calls++
	f.cluster, f.namespace, f.dbID = cluster, namespace, databaseID
	return f.sample, f.err
}

func usageContext() context.Context {
	return kubeclient.WithCluster(context.Background(), "cluster-a")
}

func TestGetUsage_reportsTheMetricsTheSourceReadsForTheDatabase(t *testing.T) {
	// Arrange
	last := metav1.NewTime(backupNow.Add(-3 * time.Hour))
	db := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) { d.Status.LastSuccessfulBackup = &last })
	sampled := backupNow.Add(-10 * time.Second)
	source := &fakeUsageSource{sample: &database.UsageSample{StorageUsedBytes: 4 << 30, Connections: 7, SampleTime: sampled}}
	svc := newService(t, newClient(t, readyEnvironment(testProject), db), database.WithUsageSource(source))

	// Act
	got, err := svc.GetUsage(usageContext(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(20), got.StorageProvisionedGB)
	require.NotNil(t, got.Sample)
	require.Equal(t, int64(4<<30), got.Sample.StorageUsedBytes)
	require.Equal(t, int32(7), got.Sample.Connections)
	require.Equal(t, last.Time, got.LastSuccessfulBackup.UTC())
	require.Equal(t, "cluster-a", source.cluster)
	require.Equal(t, testNS, source.namespace)
	require.Equal(t, dbID(1), source.dbID)
}

func TestGetUsage_hasNoSampleBeforeTheMetricsAreScraped(t *testing.T) {
	// Arrange
	source := &fakeUsageSource{}
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db")), database.WithUsageSource(source))

	// Act
	got, err := svc.GetUsage(usageContext(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Nil(t, got.Sample)
	require.Equal(t, int32(20), got.StorageProvisionedGB)
}

func TestGetUsage_doesNotQueryAStoppedDatabase(t *testing.T) {
	// Arrange
	db := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) { d.Spec.Suspended = true })
	source := &fakeUsageSource{sample: &database.UsageSample{Connections: 3}}
	svc := newService(t, newClient(t, readyEnvironment(testProject), db), database.WithUsageSource(source))

	// Act
	got, err := svc.GetUsage(usageContext(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Nil(t, got.Sample)
	require.Zero(t, source.calls)
}

func TestGetUsage_isUnavailableWithoutAMetricsSource(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db")))

	// Act
	_, err := svc.GetUsage(usageContext(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrUsageUnavailable)
}

func TestGetUsage_doesNotQueryForAnotherProjectsDatabase(t *testing.T) {
	// Arrange
	source := &fakeUsageSource{sample: &database.UsageSample{Connections: 1}}
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db")), database.WithUsageSource(source))

	// Act
	_, err := svc.GetUsage(usageContext(), "other-project", testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrDatabaseNotFound)
	require.Zero(t, source.calls)
}

func TestGetUsage_passesASourceFailureOn(t *testing.T) {
	// Arrange
	source := &fakeUsageSource{err: database.ErrUsageUnavailable}
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db")), database.WithUsageSource(source))

	// Act
	_, err := svc.GetUsage(usageContext(), testProject, testEnvID, dbID(1))

	// Assert
	require.True(t, errors.Is(err, database.ErrUsageUnavailable))
}
