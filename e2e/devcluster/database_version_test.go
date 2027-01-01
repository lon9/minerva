package devcluster

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// ownerExtensions are the trusted ones of database-service-design.md, which the owner can create.
var ownerExtensions = []string{"pgcrypto", "uuid-ossp", "pg_trgm", "citext", "hstore"}

// Every version the API accepts has an image, starts, and lets the owner (not a superuser)
// create the allowed extensions, so an image flavor without one of them fails here.
func TestDatabase_RealOperatorServesEveryVersionWithTheAllowedExtensions(t *testing.T) {
	for _, version := range []string{"16", "17", "18", "19"} {
		t.Run(version, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()

			p := provisionDatabase(ctx, t, false, func(s *paasv1beta1.DatabaseSpec) {
				s.Version = version
				s.Extensions = []paasv1beta1.DatabaseExtension{paasv1beta1.DatabaseExtensionVector}
			})

			require.Equal(t, version, p.serverMajor(ctx, t))
			password := p.appPassword(ctx, t)
			for _, extension := range ownerExtensions {
				// CNPG may still restart Postgres once after it reports Ready.
				require.Eventually(t, func() bool {
					_, err := p.psql(ctx, password, `create extension if not exists "`+extension+`"`)
					if err != nil {
						t.Logf("create %s: %v", extension, err)
					}
					return err == nil
				}, time.Minute, databasePoll, "the owner must be able to create %s", extension)
			}
			// pgvector needs superuser, so the platform creates it; the owner then uses it.
			_, err := p.psql(ctx, password, "create table items(id int, e vector(2)); insert into items values (1,'[0,0]'),(2,'[5,5]'); "+
				"create index on items using hnsw (e vector_l2_ops)")
			require.NoError(t, err)
			nearest, err := p.psql(ctx, password, "select id from items order by e <-> '[4,4]' limit 1")
			require.NoError(t, err)
			require.Equal(t, "2", nearest)
			_, err = p.psql(ctx, password, "drop extension vector cascade")
			require.Error(t, err, "the owner must not be able to drop what the platform enabled")
			collation, err := p.psql(ctx, "", "select datcollate from pg_database where datname = 'app'")
			require.NoError(t, err)
			require.Equal(t, "C", collation, "the default order must not depend on the image's libc")
		})
	}
}

// A major upgrade keeps the data, across two majors at once and into the newest one.
func TestDatabase_RealOperatorUpgradesTheMajorVersionAndKeepsData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	// Arrange
	p := provisionDatabase(ctx, t, false, func(s *paasv1beta1.DatabaseSpec) { s.Version = "17" })
	p.enableVector(ctx, t)
	_, err := p.psql(ctx, "", "create table kept(v text, e vector(2)); insert into kept values ('before-upgrade', '[1,2]')")
	require.NoError(t, err)

	// Act
	db := &paasv1beta1.Database{}
	require.NoError(t, p.c.ctrl.Get(ctx, client.ObjectKeyFromObject(p.db), db))
	patch := client.MergeFrom(db.DeepCopy())
	db.Spec.Version = "19"
	require.NoError(t, p.c.ctrl.Patch(ctx, db, patch))
	require.Eventually(t, func() bool {
		p.drive(ctx, t, paasv1beta1.DatabasePhaseReady)
		major, err := p.psql(ctx, "", "select current_setting('server_version_num')::int / 10000")
		return err == nil && major == "19"
	}, 8*time.Minute, databasePoll, "the server never came back as 19")

	// Assert
	row, err := p.psql(ctx, "", "select v || ' ' || e::text from kept")
	require.NoError(t, err)
	require.Equal(t, "before-upgrade [1,2]", row)
}

// High availability means a commit waits for one of the two replicas.
func TestDatabase_RealOperatorReplicatesSynchronouslyWithHighAvailability(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	p := provisionDatabase(ctx, t, false, func(s *paasv1beta1.DatabaseSpec) { s.HighAvailability = true })
	p.driveUntil(ctx, t, func(d *paasv1beta1.Database) bool { return d.Status.ReadyInstances == 3 })

	require.Eventually(t, func() bool {
		names, err := p.psql(ctx, "", "show synchronous_standby_names")
		if err != nil || !strings.HasPrefix(names, "ANY 1 (") {
			return false
		}
		quorum, err := p.psql(ctx, "", "select count(*) from pg_stat_replication where state = 'streaming' and sync_state = 'quorum'")
		return err == nil && quorum == "2"
	}, 2*time.Minute, databasePoll, "the replicas never became synchronous candidates")
}

// enableVector adds the extension to a running Database and waits until it is Ready again.
func (p *provisionedDatabase) enableVector(ctx context.Context, t *testing.T) {
	t.Helper()
	db := &paasv1beta1.Database{}
	require.NoError(t, p.c.ctrl.Get(ctx, client.ObjectKeyFromObject(p.db), db))
	patch := client.MergeFrom(db.DeepCopy())
	db.Spec.Extensions = []paasv1beta1.DatabaseExtension{paasv1beta1.DatabaseExtensionVector}
	require.NoError(t, p.c.ctrl.Patch(ctx, db, patch))
	p.drive(ctx, t, paasv1beta1.DatabasePhaseReady)
}

func (p *provisionedDatabase) serverMajor(ctx context.Context, t *testing.T) string {
	t.Helper()
	major, err := p.psql(ctx, "", "select current_setting('server_version_num')::int / 10000")
	require.NoError(t, err)
	return major
}
