package secretrepo_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/secret/dbtest"
	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/workloadid"
)

const unlimited = 1000

func newRepo(t *testing.T) (*secretrepo.Repository, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	return secretrepo.New(pool), pool
}

func keyring(t *testing.T, ids ...string) *secretbox.Keyring {
	t.Helper()
	keys := map[string][]byte{}
	for i, id := range ids {
		keys[id] = bytes.Repeat([]byte{byte(i + 1)}, secretbox.KeySize)
	}
	k, err := secretbox.NewKeyring(ids[0], keys)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func create(t *testing.T, r *secretrepo.Repository, projectID, name string) secretrepo.Secret {
	t.Helper()
	s, err := r.Create(context.Background(), secretrepo.NewSecret{ID: workloadid.New(workloadid.Secret), ProjectID: projectID, Name: name}, unlimited)
	if err != nil {
		t.Fatalf("create %q: %v", name, err)
	}
	return s
}

func sealer(k *secretbox.Keyring, s secretrepo.Secret, value string) secretrepo.SealFunc {
	return func(version int32) (secretbox.Sealed, error) {
		return k.Seal([]byte(value), secretrepo.VersionAAD(s.ProjectID, s.ID, version))
	}
}

func addVersion(t *testing.T, r *secretrepo.Repository, k *secretbox.Keyring, s secretrepo.Secret, value string) secretrepo.Version {
	t.Helper()
	v, err := r.AddVersion(context.Background(), s.ProjectID, s.ID, unlimited, sealer(k, s, value))
	if err != nil {
		t.Fatalf("add version: %v", err)
	}
	return v
}

func setState(t *testing.T, r *secretrepo.Repository, s secretrepo.Secret, version int32, to string) {
	t.Helper()
	_, err := r.UpdateVersionState(context.Background(), s.ProjectID, s.ID, version, func(string) (string, error) { return to, nil })
	if err != nil {
		t.Fatalf("set version %d to %s: %v", version, to, err)
	}
}

func TestCreateRefusesATakenNameIncludingADeletedOne(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	project := uuid.NewString()
	s := create(t, r, project, "db-password")

	_, err := r.Create(ctx, secretrepo.NewSecret{ID: workloadid.New(workloadid.Secret), ProjectID: project, Name: "db-password"}, unlimited)
	if !errors.Is(err, secretrepo.ErrNameTaken) {
		t.Fatalf("duplicate name: got %v, want ErrNameTaken", err)
	}

	if _, err := r.SoftDelete(ctx, project, s.ID); err != nil {
		t.Fatal(err)
	}
	_, err = r.Create(ctx, secretrepo.NewSecret{ID: workloadid.New(workloadid.Secret), ProjectID: project, Name: "db-password"}, unlimited)
	if !errors.Is(err, secretrepo.ErrNameTaken) {
		t.Fatalf("name of a deleted secret: got %v, want ErrNameTaken", err)
	}
	create(t, r, uuid.NewString(), "db-password") // another project is free to use it
}

func TestCreateLimitHoldsUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	project := uuid.NewString()
	const limit, attempts = 3, 12

	var wg sync.WaitGroup
	errs := make(chan error, attempts)
	for i := range attempts {
		wg.Go(func() {
			_, err := r.Create(ctx, secretrepo.NewSecret{ID: workloadid.New(workloadid.Secret), ProjectID: project, Name: fmt.Sprintf("s%d", i)}, limit)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	created := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, secretrepo.ErrTooManySecrets):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if created != limit {
		t.Fatalf("created %d secrets, want %d", created, limit)
	}
}

func TestConcurrentAddVersionNumbersAreUnique(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	k := keyring(t, "k1")
	s := create(t, r, uuid.NewString(), "s")
	const n = 10

	var wg sync.WaitGroup
	got := make(chan int32, n)
	for range n {
		wg.Go(func() {
			v, err := r.AddVersion(ctx, s.ProjectID, s.ID, unlimited, sealer(k, s, "v"))
			if err != nil {
				t.Error(err)
				return
			}
			got <- v.Number
		})
	}
	wg.Wait()
	close(got)

	seen := map[int32]bool{}
	for v := range got {
		seen[v] = true
	}
	for v := int32(1); v <= n; v++ {
		if !seen[v] {
			t.Fatalf("version numbers = %v, want 1..%d", seen, n)
		}
	}
	usage, err := r.KeyUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if usage["k1"] != n {
		t.Fatalf("key usage = %d, want %d", usage["k1"], n)
	}
}

func TestAddVersionLimitIgnoresDestroyedVersions(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	k := keyring(t, "k1")
	s := create(t, r, uuid.NewString(), "s")
	for range 2 {
		if _, err := r.AddVersion(ctx, s.ProjectID, s.ID, 2, sealer(k, s, "v")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.AddVersion(ctx, s.ProjectID, s.ID, 2, sealer(k, s, "v")); !errors.Is(err, secretrepo.ErrTooManyVersions) {
		t.Fatalf("over the limit: got %v, want ErrTooManyVersions", err)
	}

	setState(t, r, s, 1, secretrepo.StateDestroyed)

	v, err := r.AddVersion(ctx, s.ProjectID, s.ID, 2, sealer(k, s, "v"))
	if err != nil || v.Number != 3 {
		t.Fatalf("after destroying: version %d, err %v; want 3", v.Number, err)
	}
}

func TestAddVersionRollsBackUsageWhenSealingFails(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	s := create(t, r, uuid.NewString(), "s")
	boom := errors.New("boom")

	_, err := r.AddVersion(ctx, s.ProjectID, s.ID, unlimited, func(int32) (secretbox.Sealed, error) { return secretbox.Sealed{}, boom })

	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want the seal error", err)
	}
	usage, _ := r.KeyUsage(ctx)
	if len(usage) != 0 {
		t.Fatalf("key usage = %v, want none", usage)
	}
	v := addVersion(t, r, keyring(t, "k1"), s, "v")
	if v.Number != 1 {
		t.Fatalf("version = %d, want 1 (the failed attempt must not burn a number)", v.Number)
	}
}

func TestDestroyErasesTheCiphertext(t *testing.T) {
	ctx := context.Background()
	r, pool := newRepo(t)
	s := create(t, r, uuid.NewString(), "s")
	addVersion(t, r, keyring(t, "k1"), s, "v")

	setState(t, r, s, 1, secretrepo.StateDestroyed)

	var empty bool
	if err := pool.QueryRow(ctx, `SELECT ciphertext IS NULL AND nonce IS NULL AND key_id IS NULL AND destroy_time IS NOT NULL FROM secret_versions WHERE secret_id = $1`, s.ID).Scan(&empty); err != nil {
		t.Fatal(err)
	}
	if !empty {
		t.Fatal("destroyed version still holds ciphertext")
	}
}

func TestSchemaRefusesADestroyedVersionThatKeepsItsValue(t *testing.T) {
	ctx := context.Background()
	r, pool := newRepo(t)
	s := create(t, r, uuid.NewString(), "s")
	addVersion(t, r, keyring(t, "k1"), s, "v")

	_, err := pool.Exec(ctx, `UPDATE secret_versions SET state = 'DESTROYED', destroy_time = now() WHERE secret_id = $1`, s.ID)

	if err == nil {
		t.Fatal("expected the CHECK constraint to refuse it")
	}
}

func TestAccessResolvesLatestToTheHighestEnabledVersion(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	k := keyring(t, "k1")
	s := create(t, r, uuid.NewString(), "s")

	if _, err := r.GetForAccess(ctx, s.ProjectID, "s", 0); !errors.Is(err, secretrepo.ErrNoEnabledVersion) {
		t.Fatalf("no versions: got %v, want ErrNoEnabledVersion", err)
	}
	addVersion(t, r, k, s, "one")
	addVersion(t, r, k, s, "two")
	addVersion(t, r, k, s, "three")
	setState(t, r, s, 3, secretrepo.StateDisabled)

	got, err := r.GetForAccess(ctx, s.ProjectID, "s", 0)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := k.Open(got.Sealed, secretrepo.VersionAAD(s.ProjectID, got.SecretID, got.Number))
	if err != nil || string(plain) != "two" || got.Number != 2 {
		t.Fatalf("latest = version %d %q (err %v), want 2 \"two\"", got.Number, plain, err)
	}

	disabled, err := r.GetForAccess(ctx, s.ProjectID, "s", 3)
	if err != nil || disabled.State != secretrepo.StateDisabled {
		t.Fatalf("explicit disabled version: %+v, %v", disabled.Version, err)
	}
	if _, err := r.GetForAccess(ctx, s.ProjectID, "s", 9); !errors.Is(err, secretrepo.ErrNotFound) {
		t.Fatalf("missing version: got %v, want ErrNotFound", err)
	}
}

func TestOtherProjectCannotReachASecret(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	k := keyring(t, "k1")
	s := create(t, r, uuid.NewString(), "s")
	addVersion(t, r, k, s, "v")
	other := uuid.NewString()
	keep := func(cur string) (string, error) { return cur, nil }
	desc := "x"

	checks := map[string]func() error{
		"Get":          func() error { _, err := r.Get(ctx, other, s.ID); return err },
		"Update":       func() error { _, err := r.Update(ctx, other, s.ID, secretrepo.Update{Description: &desc}); return err },
		"SoftDelete":   func() error { _, err := r.SoftDelete(ctx, other, s.ID); return err },
		"Restore":      func() error { _, err := r.Restore(ctx, other, s.ID, time.Hour); return err },
		"AddVersion":   func() error { _, err := r.AddVersion(ctx, other, s.ID, unlimited, sealer(k, s, "v")); return err },
		"ListVersions": func() error { _, err := r.ListVersions(ctx, other, s.ID, 0, 10); return err },
		"UpdateState":  func() error { _, err := r.UpdateVersionState(ctx, other, s.ID, 1, keep); return err },
		"Access":       func() error { _, err := r.GetForAccess(ctx, other, "s", 0); return err },
	}
	for name, call := range checks {
		if err := call(); !errors.Is(err, secretrepo.ErrNotFound) {
			t.Errorf("%s from another project: got %v, want ErrNotFound", name, err)
		}
	}
}

func TestDeletedSecretHidesItsVersionsUntilRestored(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	k := keyring(t, "k1")
	s := create(t, r, uuid.NewString(), "s")
	addVersion(t, r, k, s, "v")
	deleted, err := r.SoftDelete(ctx, s.ProjectID, s.ID)
	if err != nil || deleted.DeleteTime == nil {
		t.Fatalf("delete: %+v, %v", deleted, err)
	}

	for name, call := range map[string]func() error{
		"Access":       func() error { _, err := r.GetForAccess(ctx, s.ProjectID, "s", 0); return err },
		"AddVersion":   func() error { _, err := r.AddVersion(ctx, s.ProjectID, s.ID, unlimited, sealer(k, s, "v")); return err },
		"ListVersions": func() error { _, err := r.ListVersions(ctx, s.ProjectID, s.ID, 0, 10); return err },
		"Delete again": func() error { _, err := r.SoftDelete(ctx, s.ProjectID, s.ID); return err },
	} {
		if err := call(); !errors.Is(err, secretrepo.ErrNotFound) {
			t.Errorf("%s on a deleted secret: got %v, want ErrNotFound", name, err)
		}
	}
	live, _ := r.List(ctx, secretrepo.ListParams{ProjectID: s.ProjectID, Limit: 10})
	all, _ := r.List(ctx, secretrepo.ListParams{ProjectID: s.ProjectID, Limit: 10, ShowDeleted: true})
	if len(live) != 0 || len(all) != 1 {
		t.Fatalf("list: live=%d all=%d, want 0 and 1", len(live), len(all))
	}

	if _, err := r.Restore(ctx, s.ProjectID, s.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GetForAccess(ctx, s.ProjectID, "s", 0); err != nil {
		t.Fatalf("access after restore: %v", err)
	}
	if _, err := r.Restore(ctx, s.ProjectID, s.ID, time.Hour); !errors.Is(err, secretrepo.ErrNotDeleted) {
		t.Fatalf("restore a live secret: got %v, want ErrNotDeleted", err)
	}
}

func TestUpdateRefusesAStaleExpectedTime(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	s := create(t, r, uuid.NewString(), "s")
	first := "first"
	if _, err := r.Update(ctx, s.ProjectID, s.ID, secretrepo.Update{Description: &first, ExpectUpdateTime: s.UpdateTime}); err != nil {
		t.Fatal(err)
	}

	_, err := r.Update(ctx, s.ProjectID, s.ID, secretrepo.Update{Description: &first, ExpectUpdateTime: s.UpdateTime})

	if !errors.Is(err, secretrepo.ErrStale) {
		t.Fatalf("got %v, want ErrStale", err)
	}
}

func TestPurgeRemovesOnlySecretsDeletedBeforeTheCutoffInBatches(t *testing.T) {
	ctx := context.Background()
	r, pool := newRepo(t)
	k := keyring(t, "k1")
	project := uuid.NewString()
	for i := range 3 {
		s := create(t, r, project, fmt.Sprintf("old%d", i))
		addVersion(t, r, k, s, "v")
		if _, err := r.SoftDelete(ctx, project, s.ID); err != nil {
			t.Fatal(err)
		}
	}
	create(t, r, project, "live")

	n, err := r.PurgeDeleted(ctx, time.Now().Add(-time.Hour), 10)
	if err != nil || n != 0 {
		t.Fatalf("inside the grace period: purged %d, %v", n, err)
	}
	first, err := r.PurgeDeleted(ctx, time.Now().Add(time.Hour), 2)
	if err != nil || first != 2 {
		t.Fatalf("first batch: purged %d, %v", first, err)
	}
	second, err := r.PurgeDeleted(ctx, time.Now().Add(time.Hour), 2)
	if err != nil || second != 1 {
		t.Fatalf("second batch: purged %d, %v", second, err)
	}
	var secrets, versions int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM secrets), (SELECT count(*) FROM secret_versions)`).Scan(&secrets, &versions); err != nil {
		t.Fatal(err)
	}
	if secrets != 1 || versions != 0 {
		t.Fatalf("remaining secrets=%d versions=%d, want 1 and 0", secrets, versions)
	}
}

func TestDeleteProjectRemovesEveryRowOfThatProjectOnly(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	k := keyring(t, "k1")
	project, other := uuid.NewString(), uuid.NewString()
	for i := range 3 {
		addVersion(t, r, k, create(t, r, project, fmt.Sprintf("s%d", i)), "v")
	}
	create(t, r, other, "keep")

	total := 0
	for {
		n, err := r.DeleteProjectBatch(ctx, project, 2)
		if err != nil {
			t.Fatal(err)
		}
		total += n
		if n == 0 {
			break
		}
	}

	left, _ := r.List(ctx, secretrepo.ListParams{ProjectID: project, Limit: 10, ShowDeleted: true})
	kept, _ := r.List(ctx, secretrepo.ListParams{ProjectID: other, Limit: 10})
	if total != 3 || len(left) != 0 || len(kept) != 1 {
		t.Fatalf("deleted=%d left=%d kept=%d, want 3, 0, 1", total, len(left), len(kept))
	}
	_, err := r.Create(ctx, secretrepo.NewSecret{ID: "sec-late000000", ProjectID: project, Name: "late"}, 10)
	if !errors.Is(err, secretrepo.ErrProjectDeleted) {
		t.Fatalf("Create after Project deletion = %v, want ErrProjectDeleted", err)
	}
}

func TestACiphertextCopiedToAnotherVersionOrSecretDoesNotOpen(t *testing.T) {
	ctx := context.Background()
	r, pool := newRepo(t)
	k := keyring(t, "k1")
	project := uuid.NewString()
	a, b := create(t, r, project, "a"), create(t, r, project, "b")
	addVersion(t, r, k, a, "a1")
	addVersion(t, r, k, a, "a2")
	addVersion(t, r, k, b, "b1")

	for name, dest := range map[string]struct {
		secretID string
		version  int32
	}{"another version": {a.ID, 2}, "another secret": {b.ID, 1}} {
		if _, err := pool.Exec(ctx, `
			UPDATE secret_versions d SET ciphertext = s.ciphertext, nonce = s.nonce, key_id = s.key_id
			FROM secret_versions s WHERE s.secret_id = $1 AND s.version = 1 AND d.secret_id = $2 AND d.version = $3`,
			a.ID, dest.secretID, dest.version); err != nil {
			t.Fatal(err)
		}
		secretName := "a"
		if dest.secretID == b.ID {
			secretName = "b"
		}
		got, err := r.GetForAccess(ctx, project, secretName, dest.version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := k.Open(got.Sealed, secretrepo.VersionAAD(project, got.SecretID, got.Number)); !errors.Is(err, secretbox.ErrDecrypt) {
			t.Errorf("%s: open returned %v, want ErrDecrypt", name, err)
		}
	}
}

func TestRewrapWalksInKeyOrderAndCountsTheNewKey(t *testing.T) {
	ctx := context.Background()
	r, _ := newRepo(t)
	oldRing := keyring(t, "k1")
	s := create(t, r, uuid.NewString(), "s")
	for range 3 {
		addVersion(t, r, oldRing, s, "v")
	}
	setState(t, r, s, 2, secretrepo.StateDestroyed)

	first, err := r.ListForRewrap(ctx, "k2", "", 0, 1)
	if err != nil || len(first) != 1 || first[0].Number != 1 {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	second, err := r.ListForRewrap(ctx, "k2", first[0].SecretID, first[0].Number, 10)
	if err != nil || len(second) != 1 || second[0].Number != 3 {
		t.Fatalf("second page must skip the destroyed version: %+v, %v", second, err)
	}

	next := secretbox.Sealed{Ciphertext: []byte("c"), Nonce: []byte("n"), KeyID: "k2"}
	swapped, err := r.RewrapVersion(ctx, first[0].SecretID, 1, first[0].Sealed, next)
	if err != nil || !swapped {
		t.Fatalf("swap: %v %v", swapped, err)
	}
	again, err := r.RewrapVersion(ctx, first[0].SecretID, 1, first[0].Sealed, next)
	if err != nil || again {
		t.Fatalf("second swap from the same old value: %v %v, want false", again, err)
	}
	usage, _ := r.KeyUsage(ctx)
	if usage["k2"] != 1 {
		t.Fatalf("k2 usage = %d, want 1", usage["k2"])
	}
}

func TestRestoreRefusesASecretDeletedLongerAgoThanTheGracePeriod(t *testing.T) {
	ctx := context.Background()
	r, pool := newRepo(t)
	s := create(t, r, uuid.NewString(), "old")
	if _, err := r.SoftDelete(ctx, s.ProjectID, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE secrets SET delete_time = now() - interval '2 hours' WHERE secret_id = $1`, s.ID); err != nil {
		t.Fatal(err)
	}

	_, err := r.Restore(ctx, s.ProjectID, s.ID, time.Hour)

	if !errors.Is(err, secretrepo.ErrNotFound) {
		t.Fatalf("Restore = %v, want ErrNotFound", err)
	}
}
