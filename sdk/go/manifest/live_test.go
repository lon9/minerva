package manifest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestCompareConfig(t *testing.T) {
	live := &configv1.ConfigRevision{
		Name: "app-3", ConfigName: "app", Revision: 3,
		Data:       map[string]string{"A": "1"},
		SecretRefs: []*configv1.SecretRef{{Name: "TOKEN", Secret: "token", Version: 1}},
	}
	tests := []struct {
		name       string
		desired    *configv1.CreateConfigRevisionRequest
		live       *configv1.ConfigRevision
		wantAction Action
		wantPaths  []string
	}{
		{
			name:       "creates the first revision when the config does not exist",
			desired:    &configv1.CreateConfigRevisionRequest{Data: map[string]string{"A": "1"}},
			wantAction: ActionCreate,
		},
		{
			name:       "does nothing when data and secret refs match",
			desired:    &configv1.CreateConfigRevisionRequest{Data: map[string]string{"A": "1"}},
			live:       live,
			wantAction: ActionNone,
		},
		{
			name:       "needs a new revision when data differs",
			desired:    &configv1.CreateConfigRevisionRequest{Data: map[string]string{"A": "2"}},
			live:       live,
			wantAction: ActionUpdate,
			wantPaths:  []string{"data"},
		},
		{
			name:       "needs a new revision when only a secret version changes",
			desired:    &configv1.CreateConfigRevisionRequest{Data: map[string]string{"A": "1"}, SecretRefs: []*configv1.SecretRef{{Name: "TOKEN", Secret: "token", Version: 2}}},
			live:       live,
			wantAction: ActionUpdate,
			wantPaths:  []string{"secret_refs"},
		},
		{
			name: "needs a new revision when database refs differ",
			desired: &configv1.CreateConfigRevisionRequest{
				Data:         map[string]string{"A": "1"},
				DatabaseRefs: []*configv1.DatabaseRef{{Name: "DB", DatabaseId: "d1", Key: "uri"}},
			},
			live:       live,
			wantAction: ActionUpdate,
			wantPaths:  []string{"database_refs"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var actual *configv1.ConfigRevision
			var change Change
			var err error
			if tt.live == nil {
				change, err = Compare(tt.desired, nil)
			} else {
				actual = tt.live
				change, err = Compare(tt.desired, actual)
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantAction, change.Action)
			assert.Equal(t, tt.wantPaths, change.Paths)
		})
	}
}

func TestLatestConfigRevision(t *testing.T) {
	revs := []*configv1.ConfigRevision{
		{Name: "app-2", ConfigName: "app", Revision: 2},
		{Name: "app-10", ConfigName: "app", Revision: 10},
		{Name: "app-9", ConfigName: "app", Revision: 9},
		{Name: "other-99", ConfigName: "other", Revision: 99},
	}

	assert.Equal(t, "app-10", LatestConfigRevision(revs, "app").GetName(), "highest revision, compared numerically")
	assert.Nil(t, LatestConfigRevision(revs, "missing"))
	assert.Nil(t, LatestConfigRevision(nil, "app"))
}

func TestFindByName(t *testing.T) {
	envs := []*projectv1.Environment{{EnvironmentId: "1", Name: "dev"}, {EnvironmentId: "2", Name: "prod"}}

	got, err := findByName(envs, "prod", (*projectv1.Environment).GetName)
	require.NoError(t, err)
	assert.Equal(t, "2", got.GetEnvironmentId())

	got, err = findByName(envs, "stg", (*projectv1.Environment).GetName)
	require.NoError(t, err)
	assert.Nil(t, got, "absent resource is nil, not an error")

	dup := append(envs, &projectv1.Environment{EnvironmentId: "3", Name: "dev"})
	_, err = findByName(dup, "dev", (*projectv1.Environment).GetName)
	assert.Error(t, err, "two resources with one name must not be guessed between")
}
