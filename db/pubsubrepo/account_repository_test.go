package pubsubrepo_test

import (
	"context"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
)

func TestAccountRepository_EnsureIsIdempotentAndKeepsFirstKey(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()

	first, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "AFIRST", SigningKeyRef: "ref-1"})
	require.NoError(t, err)
	second, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "ASECOND", SigningKeyRef: "ref-2"})
	require.NoError(t, err)

	require.Equal(t, "AFIRST", first.AccountPublicKey)
	require.Equal(t, "AFIRST", second.AccountPublicKey, "a concurrent loser must adopt the winner's key")
	require.Equal(t, "ref-1", second.SigningKeyRef)
	require.Equal(t, "PENDING", second.State)
	require.Equal(t, int64(1), second.JWTVersion)
}

func TestAccountRepository_GetOfUnknownProjectIsNotFound(t *testing.T) {
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))

	_, err := r.Get(context.Background(), uuid.New().String())

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestAccountRepository_BumpJWTVersionIncrementsEachTime(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	_, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "AKEY", SigningKeyRef: "ref"})
	require.NoError(t, err)

	v2, err := r.BumpJWTVersion(ctx, project)
	require.NoError(t, err)
	v3, err := r.BumpJWTVersion(ctx, project)
	require.NoError(t, err)

	require.Equal(t, int64(2), v2)
	require.Equal(t, int64(3), v3)
}

func TestAccountRepository_BumpJWTVersionOfUnknownProjectIsNotFound(t *testing.T) {
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))

	_, err := r.BumpJWTVersion(context.Background(), uuid.New().String())

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func ensureAccount(t *testing.T, r *pubsubrepo.AccountRepository, project string) pubsubrepo.Account {
	t.Helper()
	a, err := r.Ensure(context.Background(), pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "A" + project, SigningKeyRef: "ref-" + project})
	require.NoError(t, err)
	return a
}

func TestAccountRepository_LeaseDueReturnsPendingAccountOnlyOnce(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	created := ensureAccount(t, r, uuid.New().String())

	first, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)
	second, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)

	require.Len(t, first, 1)
	require.Equal(t, created.ProjectID, first[0].ProjectID)
	require.Empty(t, second)
}

func TestAccountRepository_ConvergedActivatesAndSchedulesResync(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := ensureAccount(t, r, project)

	require.NoError(t, r.Converged(ctx, project, created.JWTVersion, "OKEY", time.Hour))
	got, err := r.Get(ctx, project)
	require.NoError(t, err)
	due, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)

	require.Equal(t, "ACTIVE", got.State)
	require.Empty(t, due)
	require.WithinDuration(t, time.Now().Add(time.Hour), got.NextAttemptAt, time.Minute)
}

func TestAccountRepository_BumpMakesActiveAccountDueAgain(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := ensureAccount(t, r, project)
	require.NoError(t, r.Converged(ctx, project, created.JWTVersion, "OKEY", time.Hour))

	_, err := r.BumpJWTVersion(ctx, project)
	require.NoError(t, err)
	due, err := r.LeaseDue(ctx, 10, time.Minute)

	require.NoError(t, err)
	require.Len(t, due, 1)
	require.Equal(t, int64(2), due[0].JWTVersion)
}

func TestAccountRepository_ConvergedKeepsAccountDueWhenJWTChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := ensureAccount(t, r, project)
	leased, err := r.LeaseDue(ctx, 10, time.Hour)
	require.NoError(t, err)
	require.Len(t, leased, 1)
	_, err = r.BumpJWTVersion(ctx, project)
	require.NoError(t, err)

	require.NoError(t, r.Converged(ctx, project, created.JWTVersion, "OKEY", time.Hour))
	due, err := r.LeaseDue(ctx, 10, time.Minute)

	require.NoError(t, err)
	require.Len(t, due, 1, "the revocation added after the push was read must still be pushed")
}

func TestAccountRepository_MarkDeletingIsIdempotentAndKeepsTheRowVisible(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	_, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "AKEY", SigningKeyRef: "ref"})
	require.NoError(t, err)

	require.NoError(t, r.MarkDeleting(ctx, project))
	require.NoError(t, r.MarkDeleting(ctx, project))

	got, err := r.Get(ctx, project)
	require.NoError(t, err, "a DELETING Account stays readable so a retried purge can finish it")
	require.Equal(t, "DELETING", got.State)
}

func TestAccountRepository_MarkDeletingOfUnknownProjectIsNotFound(t *testing.T) {
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))

	err := r.MarkDeleting(context.Background(), uuid.New().String())

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestAccountRepository_MarkDeletedHidesTheAccountAndNeedsDeletingFirst(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	_, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "AKEY", SigningKeyRef: "ref"})
	require.NoError(t, err)

	errTooEarly := r.MarkDeleted(ctx, project)
	require.NoError(t, r.MarkDeleting(ctx, project))
	errDeleted := r.MarkDeleted(ctx, project)
	_, errGet := r.Get(ctx, project)

	require.ErrorIs(t, errTooEarly, pubsubrepo.ErrNotFound, "an ACTIVE Account must not jump to DELETED")
	require.NoError(t, errDeleted)
	require.ErrorIs(t, errGet, pubsubrepo.ErrNotFound)
}

func TestAccountRepository_RecordFailureBacksOffAndConvergedClearsIt(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := ensureAccount(t, r, project)

	require.NoError(t, r.RecordFailure(ctx, project, "nats down"))
	failed, err := r.Get(ctx, project)
	require.NoError(t, err)
	require.NoError(t, r.Converged(ctx, project, created.JWTVersion, "OKEY", time.Hour))
	healed, err := r.Get(ctx, project)
	require.NoError(t, err)

	require.Equal(t, "nats down", failed.FailureReason)
	require.Equal(t, 1, failed.FailureCount)
	require.WithinDuration(t, time.Now().Add(pubsubrepo.FailureBackoffBase), failed.NextAttemptAt, 5*time.Second)
	require.Empty(t, healed.FailureReason)
	require.Zero(t, healed.FailureCount)
}

func TestAccountRepository_SuspendBumpsVersionAndResumeClearsIt(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	_, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: project, AccountPublicKey: "AKEY", SigningKeyRef: "ref"})
	require.NoError(t, err)

	suspended, err := r.Suspend(ctx, project, "abuse")
	require.NoError(t, err)
	again, err := r.Suspend(ctx, project, "second reason")
	require.NoError(t, err)
	resumed, err := r.Resume(ctx, project)
	require.NoError(t, err)

	require.NotNil(t, suspended.SuspendedAt)
	require.Equal(t, "abuse", suspended.SuspendReason)
	require.Equal(t, int64(2), suspended.JWTVersion)
	require.Equal(t, "abuse", again.SuspendReason, "suspending twice keeps the first reason")
	require.Equal(t, int64(2), again.JWTVersion, "a no-op suspend must not schedule another push")
	require.Nil(t, resumed.SuspendedAt)
	require.Equal(t, int64(3), resumed.JWTVersion)
}

func TestAccountRepository_SuspendOfUnknownProjectIsNotFound(t *testing.T) {
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))

	_, err := r.Suspend(context.Background(), uuid.New().String(), "abuse")

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestAccountRepository_ListAllFiltersSuspendedAndPages(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	var ids []string
	for _, key := range []string{"A1", "A2", "A3"} {
		p := uuid.New().String()
		ids = append(ids, p)
		_, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: p, AccountPublicKey: key, SigningKeyRef: "ref"})
		require.NoError(t, err)
	}
	_, err := r.Suspend(ctx, ids[1], "abuse")
	require.NoError(t, err)

	all, next, err := r.ListAll(ctx, pubsubrepo.AccountFilter{}, 2, "")
	require.NoError(t, err)
	rest, rnext, err := r.ListAll(ctx, pubsubrepo.AccountFilter{}, 2, next)
	require.NoError(t, err)
	onlySuspended, _, err := r.ListAll(ctx, pubsubrepo.AccountFilter{SuspendedOnly: true}, 10, "")
	require.NoError(t, err)

	require.Len(t, all, 2)
	require.NotEmpty(t, next)
	require.Len(t, rest, 1)
	require.Empty(t, rnext)
	require.Len(t, onlySuspended, 1)
	require.Equal(t, ids[1], onlySuspended[0].ProjectID)
}

func TestAccountRepository_CountByStateSkipsDeleted(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	for i, key := range []string{"A1", "A2"} {
		_, err := r.Ensure(ctx, pubsubrepo.NewAccount{ProjectID: uuid.New().String(), AccountPublicKey: key, SigningKeyRef: fmt.Sprintf("ref-%d", i)})
		require.NoError(t, err)
	}

	got, err := r.CountByState(ctx)

	require.NoError(t, err)
	require.Equal(t, map[string]int{"PENDING": 2}, got)
}

func TestAccountRepository_ConvergedRecordsTheSigningKeyOfThePush(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := ensureAccount(t, r, project)
	require.NoError(t, r.Converged(ctx, project, created.JWTVersion, "OLD", time.Hour))

	require.NoError(t, r.Converged(ctx, project, created.JWTVersion, "NEW", time.Hour))
	got, err := r.Get(ctx, project)

	require.NoError(t, err)
	require.Equal(t, "NEW", got.SignedBy)
}

func TestAccountRepository_CountNotSignedByCountsAccountsStillOnTheOldKey(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewAccountRepository(dbtest.NewPostgres(t))
	moved, stale, fresh := uuid.New().String(), uuid.New().String(), uuid.New().String()
	for _, p := range []string{moved, stale, fresh} {
		ensureAccount(t, r, p)
	}
	require.NoError(t, r.Converged(ctx, moved, 1, "NEW", time.Hour))
	require.NoError(t, r.Converged(ctx, stale, 1, "OLD", time.Hour))

	n, err := r.CountNotSignedBy(ctx, "NEW")

	require.NoError(t, err)
	require.Equal(t, 1, n, "only the ACTIVE account on OLD still depends on it; the never-pushed one has no JWT in the cluster")
}
