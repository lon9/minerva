package secret_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/secret"
)

const (
	testProject  = "11111111-1111-4111-8111-111111111111"
	otherProject = "22222222-2222-4222-8222-222222222222"
)

// memStore is an in-memory secret.Store. The SQL behaviour itself is tested in
// db/secretrepo; this only mirrors its contract.
type memStore struct {
	deletedProjects map[string]bool
	mu              sync.Mutex
	clock           time.Time
	secrets         map[string]secretrepo.Secret
	versions        map[string][]secretrepo.SealedVersion
	calls           int
	// err, when set, fails every call after counting it.
	err error
}

var _ secret.Store = (*memStore)(nil)

func newMemStore() *memStore {
	return &memStore{deletedProjects: map[string]bool{}, clock: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), secrets: map[string]secretrepo.Secret{}, versions: map[string][]secretrepo.SealedVersion{}}
}

// advance moves the store's clock forward, as time passing does for the database's now().
func (m *memStore) advance(d time.Duration) { m.clock = m.clock.Add(d) }

func (m *memStore) enter() (func(), error) {
	m.mu.Lock()
	m.calls++
	m.clock = m.clock.Add(time.Second)
	return m.mu.Unlock, m.err
}

func (m *memStore) find(projectID, secretID string) (secretrepo.Secret, bool) {
	s, ok := m.secrets[secretID]
	return s, ok && s.ProjectID == projectID
}

func (m *memStore) live(projectID, secretID string) (secretrepo.Secret, error) {
	s, ok := m.find(projectID, secretID)
	if !ok || s.DeleteTime != nil {
		return secretrepo.Secret{}, secretrepo.ErrNotFound
	}
	return s, nil
}

func (m *memStore) Create(_ context.Context, in secretrepo.NewSecret, limit int) (secretrepo.Secret, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Secret{}, err
	}
	if m.deletedProjects[in.ProjectID] {
		return secretrepo.Secret{}, secretrepo.ErrProjectDeleted
	}
	n := 0
	for _, s := range m.secrets {
		if s.ProjectID != in.ProjectID {
			continue
		}
		if s.Name == in.Name {
			return secretrepo.Secret{}, secretrepo.ErrNameTaken
		}
		n++
	}
	if n >= limit {
		return secretrepo.Secret{}, secretrepo.ErrTooManySecrets
	}
	s := secretrepo.Secret{ID: in.ID, ProjectID: in.ProjectID, TaskID: in.TaskID, Name: in.Name, Description: in.Description, Labels: in.Labels, CreateTime: m.clock, UpdateTime: m.clock}
	m.secrets[s.ID] = s
	return s, nil
}

func (m *memStore) Get(_ context.Context, projectID, secretID string) (secretrepo.Secret, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Secret{}, err
	}
	s, ok := m.find(projectID, secretID)
	if !ok {
		return secretrepo.Secret{}, secretrepo.ErrNotFound
	}
	return s, nil
}

func (m *memStore) List(_ context.Context, p secretrepo.ListParams) ([]secretrepo.Secret, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return nil, err
	}
	var out []secretrepo.Secret
	for _, s := range m.secrets {
		if s.ProjectID == p.ProjectID && s.ID > p.AfterID && (p.Name == "" || s.Name == p.Name) && (p.ShowDeleted || s.DeleteTime == nil) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b secretrepo.Secret) int { return strings.Compare(a.ID, b.ID) })
	if len(out) > p.Limit {
		out = out[:p.Limit]
	}
	return out, nil
}

func (m *memStore) Update(_ context.Context, projectID, secretID string, u secretrepo.Update) (secretrepo.Secret, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Secret{}, err
	}
	s, err := m.live(projectID, secretID)
	if err != nil {
		return s, err
	}
	if !u.ExpectUpdateTime.IsZero() && !u.ExpectUpdateTime.Equal(s.UpdateTime) {
		return secretrepo.Secret{}, secretrepo.ErrStale
	}
	if u.Description != nil {
		s.Description = *u.Description
	}
	if u.Labels != nil {
		s.Labels = *u.Labels
	}
	s.UpdateTime = m.clock
	m.secrets[s.ID] = s
	return s, nil
}

func (m *memStore) SoftDelete(_ context.Context, projectID, secretID string) (secretrepo.Secret, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Secret{}, err
	}
	s, err := m.live(projectID, secretID)
	if err != nil {
		return s, err
	}
	at := m.clock
	s.DeleteTime, s.UpdateTime = &at, at
	m.secrets[s.ID] = s
	return s, nil
}

func (m *memStore) Restore(_ context.Context, projectID, secretID string, grace time.Duration) (secretrepo.Secret, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Secret{}, err
	}
	s, ok := m.find(projectID, secretID)
	if !ok {
		return secretrepo.Secret{}, secretrepo.ErrNotFound
	}
	if s.DeleteTime == nil {
		return secretrepo.Secret{}, secretrepo.ErrNotDeleted
	}
	if m.clock.Sub(*s.DeleteTime) > grace {
		return secretrepo.Secret{}, secretrepo.ErrNotFound
	}
	s.DeleteTime, s.UpdateTime = nil, m.clock
	m.secrets[s.ID] = s
	return s, nil
}

func (m *memStore) AddVersion(_ context.Context, projectID, secretID string, limit int, seal secretrepo.SealFunc) (secretrepo.Version, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Version{}, err
	}
	if _, err := m.live(projectID, secretID); err != nil {
		return secretrepo.Version{}, err
	}
	alive := 0
	for _, v := range m.versions[secretID] {
		if v.State != secretrepo.StateDestroyed {
			alive++
		}
	}
	if alive >= limit {
		return secretrepo.Version{}, secretrepo.ErrTooManyVersions
	}
	n := int32(len(m.versions[secretID]) + 1)
	sealed, err := seal(n)
	if err != nil {
		return secretrepo.Version{}, err
	}
	v := secretrepo.Version{SecretID: secretID, Number: n, State: secretrepo.StateEnabled, CreateTime: m.clock}
	m.versions[secretID] = append(m.versions[secretID], secretrepo.SealedVersion{Version: v, Sealed: sealed})
	return v, nil
}

func (m *memStore) ListVersions(_ context.Context, projectID, secretID string, before int32, limit int) ([]secretrepo.Version, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return nil, err
	}
	if _, err := m.live(projectID, secretID); err != nil {
		return nil, err
	}
	var out []secretrepo.Version
	for _, v := range slices.Backward(m.versions[secretID]) {
		if (before == 0 || v.Number < before) && len(out) < limit {
			out = append(out, v.Version)
		}
	}
	return out, nil
}

func (m *memStore) UpdateVersionState(_ context.Context, projectID, secretID string, version int32, decide func(string) (string, error)) (secretrepo.Version, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.Version{}, err
	}
	if _, err := m.live(projectID, secretID); err != nil {
		return secretrepo.Version{}, err
	}
	if version < 1 || int(version) > len(m.versions[secretID]) {
		return secretrepo.Version{}, secretrepo.ErrNotFound
	}
	v := &m.versions[secretID][version-1]
	next, err := decide(v.State)
	if err != nil {
		return secretrepo.Version{}, err
	}
	if next == secretrepo.StateDestroyed && v.State != next {
		at := m.clock
		v.DestroyTime, v.Sealed = &at, secretbox.Sealed{}
	}
	v.State = next
	return v.Version, nil
}

func (m *memStore) GetForAccess(_ context.Context, projectID, name string, version int32) (secretrepo.SealedVersion, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return secretrepo.SealedVersion{}, err
	}
	for id, s := range m.secrets {
		if s.ProjectID != projectID || s.Name != name || s.DeleteTime != nil {
			continue
		}
		for _, v := range slices.Backward(m.versions[id]) {
			if (version == 0 && v.State == secretrepo.StateEnabled) || v.Number == version {
				return v, nil
			}
		}
		if version == 0 {
			return secretrepo.SealedVersion{}, secretrepo.ErrNoEnabledVersion
		}
	}
	return secretrepo.SealedVersion{}, secretrepo.ErrNotFound
}

func (m *memStore) DeleteProjectBatch(_ context.Context, projectID string, limit int) (int, error) {
	done, err := m.enter()
	defer done()
	if err != nil {
		return 0, err
	}
	m.deletedProjects[projectID] = true
	n := 0
	for id, s := range m.secrets {
		if s.ProjectID == projectID && n < limit {
			delete(m.secrets, id)
			delete(m.versions, id)
			n++
		}
	}
	return n, nil
}

func testKeys(t *testing.T) *secretbox.Keyring {
	t.Helper()
	k, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	require.NoError(t, err)
	return k
}

func testLimits() secret.Limits {
	return secret.Limits{MaxSecretsPerProject: 3, MaxVersionsPerSecret: 3, MaxValueBytes: 16, DeleteGrace: time.Hour}
}

func newService(t *testing.T, store secret.Store) *secret.Service {
	t.Helper()
	return secret.NewService(store, testKeys(t), testLimits())
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func request[T any](msg *T) *T { return withCaller(msg) }

func (m *memStore) ListByTask(_ context.Context, projectID, taskID string) ([]secretrepo.Secret, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []secretrepo.Secret
	for _, s := range m.secrets {
		if s.ProjectID == projectID && s.TaskID == taskID && s.DeleteTime == nil {
			out = append(out, s)
		}
	}
	return out, nil
}
