package config_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/config"
)

const testKVID = "kv-0000000001"

func existingKVStore(id string) *paasv1beta1.KVStore {
	return &paasv1beta1.KVStore{Name: id, Namespace: testNS}
}

func TestCreateConfigRevision_StoresKVRefsSortedByNameAlongsideDatabaseRefs(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingKVStore(testKVID), existingDatabase(testDatabaseID))
	in := createInput("app")
	in.Data = nil
	in.DatabaseRefs = []paasv1beta1.DatabaseRef{{Name: "DB_URL", DatabaseID: testDatabaseID, Key: paasv1beta1.DatabaseKeyURI}}
	in.KVRefs = []paasv1beta1.KVRef{
		{Name: "REDIS_URL", KVID: testKVID, Key: paasv1beta1.KVKeyURI},
		{Name: "REDIS_CA", KVID: testKVID, Key: paasv1beta1.KVKeyCACert},
	}

	// Act
	got, err := newService(c, newSecretStore()).CreateConfigRevision(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []paasv1beta1.KVRef{in.KVRefs[1], in.KVRefs[0]}, got.Spec.KVRefs)
	require.Len(t, got.Spec.DatabaseRefs, 1)
	require.Empty(t, got.Spec.SecretName, "a ref carries no value")
}

func TestCreateConfigRevision_RejectsKVRefsThatCannotBeResolved(t *testing.T) {
	ref := func(mutate func(*paasv1beta1.KVRef)) paasv1beta1.KVRef {
		r := paasv1beta1.KVRef{Name: "REDIS_URL", KVID: testKVID, Key: paasv1beta1.KVKeyURI}
		mutate(&r)
		return r
	}
	same := func(*paasv1beta1.KVRef) {}
	cases := map[string]struct {
		refs   []paasv1beta1.KVRef
		dbRefs []paasv1beta1.DatabaseRef
		data   map[string]string
	}{
		"kvstore not in this environment": {refs: []paasv1beta1.KVRef{ref(func(r *paasv1beta1.KVRef) { r.KVID = "kv-0000000009" })}},
		"malformed kvstore id":            {refs: []paasv1beta1.KVRef{ref(func(r *paasv1beta1.KVRef) { r.KVID = "../x" })}},
		"a database id is not a kv id":    {refs: []paasv1beta1.KVRef{ref(func(r *paasv1beta1.KVRef) { r.KVID = testDatabaseID })}},
		"unknown key":                     {refs: []paasv1beta1.KVRef{ref(func(r *paasv1beta1.KVRef) { r.Key = "tls.key" })}},
		"bad variable name":               {refs: []paasv1beta1.KVRef{ref(func(r *paasv1beta1.KVRef) { r.Name = "1-bad" })}},
		"reserved variable name":          {refs: []paasv1beta1.KVRef{ref(func(r *paasv1beta1.KVRef) { r.Name = "MINERVA_X" })}},
		"duplicate name":                  {refs: []paasv1beta1.KVRef{ref(same), ref(func(r *paasv1beta1.KVRef) { r.Key = paasv1beta1.KVKeyHost })}},
		"name also in data":               {refs: []paasv1beta1.KVRef{ref(same)}, data: map[string]string{"REDIS_URL": "x"}},
		"name also in database_refs": {
			refs:   []paasv1beta1.KVRef{ref(same)},
			dbRefs: []paasv1beta1.DatabaseRef{{Name: "REDIS_URL", DatabaseID: testDatabaseID, Key: paasv1beta1.DatabaseKeyURI}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store := newSecretStore()
			c := newClient(t, readyEnvironment(testProject), existingKVStore(testKVID), existingDatabase(testDatabaseID))
			in := createInput("app")
			in.KVRefs, in.DatabaseRefs = tc.refs, tc.dbRefs
			if tc.data != nil {
				in.Data = tc.data
			}

			// Act
			_, err := newService(c, store).CreateConfigRevision(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, config.ErrInvalidArgument)
			require.Empty(t, store.secrets, "nothing may be written when the refs are rejected")
		})
	}
}

func TestCreateConfigRevision_AKVRefAloneIsAValidRevision(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingKVStore(testKVID))
	in := createInput("app")
	in.Data = nil
	in.KVRefs = []paasv1beta1.KVRef{{Name: "REDIS_PASSWORD", KVID: testKVID, Key: paasv1beta1.KVKeyPassword}}

	// Act
	_, err := newService(c, newSecretStore()).CreateConfigRevision(context.Background(), in)

	// Assert
	require.NoError(t, err)
}
