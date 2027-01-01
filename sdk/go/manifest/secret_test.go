package manifest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

const secretManifest = `
apiVersion: minerva.dev/v1
kind: Config
metadata: {name: web, project: p, environment: dev}
spec:
  secretRefs:
    - {name: TOKEN, secret: api-token, version: 1}
---
apiVersion: minerva.dev/v1
kind: Secret
metadata: {name: api-token, project: p}
spec:
  description: token for the payment API
`

func TestParseSecret(t *testing.T) {
	rs, err := Parse(strings.NewReader(secretManifest))
	require.NoError(t, err)
	require.Len(t, rs, 2)
	assert.Equal(t, KindSecret, rs[1].Kind)
	assert.Equal(t, "token for the payment API", rs[1].Spec.(*secretv1.CreateSecretRequest).GetDescription())
}

func TestParseSecretRejectsWhatAManifestMustNotCarry(t *testing.T) {
	for name, doc := range map[string]string{
		"a value":         "apiVersion: minerva.dev/v1\nkind: Secret\nmetadata: {name: s}\nspec: {data: c2VjcmV0}\n",
		"labels":          "apiVersion: minerva.dev/v1\nkind: Secret\nmetadata: {name: s}\nspec: {labels: {a: b}}\n",
		"an environment":  "apiVersion: minerva.dev/v1\nkind: Secret\nmetadata: {name: s, environment: dev}\n",
		"an invalid name": "apiVersion: minerva.dev/v1\nkind: Secret\nmetadata: {name: Not_Valid}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(doc))
			assert.Error(t, err)
		})
	}
}

func TestOrderPutsASecretBeforeTheConfigThatReferencesIt(t *testing.T) {
	rs, err := Parse(strings.NewReader(secretManifest))
	require.NoError(t, err)

	ordered, err := Order(rs)

	require.NoError(t, err)
	assert.Equal(t, []Kind{KindSecret, KindConfig}, []Kind{ordered[0].Kind, ordered[1].Kind})
}

func TestBuildPlanWarnsThatANewSecretHasNoValueYet(t *testing.T) {
	cfg := envScoped(resolved(KindConfig, "web", &configv1.CreateConfigRevisionRequest{
		SecretRefs: []*configv1.SecretRef{{Name: "TOKEN", Secret: "api-token", Version: 1}},
	}, nil))
	sec := resolved(KindSecret, "api-token", &secretv1.CreateSecretRequest{}, nil)

	plan, err := BuildPlan(context.Background(), &fakeFinder{}, []Resolved{sec, cfg}, Marking{})

	require.NoError(t, err)
	warnings := strings.Join(plan.Entries[1].Warnings, "\n")
	assert.Contains(t, warnings, "api-token")
	assert.Contains(t, warnings, "give it a value")
	assert.NotContains(t, warnings, "minerva ", "the Console shows this too")
	assert.Equal(t, []SecretRef{{ProjectID: "p1", Name: "api-token"}}, plan.EmptySecrets())
}

func TestFindSecret(t *testing.T) {
	purge := timestamppb.New(time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC))
	live := []*secretv1.Secret{
		{SecretId: "sec-1", Name: "kept"},
		{SecretId: "sec-2", Name: "gone", DeleteTime: timestamppb.Now(), PurgeTime: purge},
	}

	got, err := findSecret(live, "kept")
	require.NoError(t, err)
	assert.Equal(t, "sec-1", got.GetSecretId())

	got, err = findSecret(live, "absent")
	require.NoError(t, err)
	assert.Nil(t, got)

	_, err = findSecret(live, "gone")
	require.Error(t, err, "a deleted Secret keeps its name: planning a create would only fail later")
	assert.Contains(t, err.Error(), "minerva secrets restore gone")
	assert.Contains(t, err.Error(), "2026-12-15T09:00:00Z")
}

func TestSecretIsDeletedOnlyWithItsNameTypedAgain(t *testing.T) {
	assert.True(t, KindSecret.HoldsData())
	assert.Contains(t, prunable, KindSecret)
	assert.True(t, pendingDeletion(&secretv1.Secret{DeleteTime: timestamppb.Now()}))
	assert.False(t, pendingDeletion(&secretv1.Secret{}))
}

func TestSecretUpdateRequestSendsTheDescriptionWithTheEtag(t *testing.T) {
	res := resolved(KindSecret, "api-token", &secretv1.CreateSecretRequest{Description: "new"}, nil)
	res.ProjectID = "p1"
	live := &secretv1.Secret{SecretId: "sec-1", Name: "api-token", Description: "old", Etag: "3"}

	change, err := CompareDeclared(res.Spec, live, res.Declared)
	require.NoError(t, err)
	assert.Equal(t, ActionUpdate, change.Action)

	req, err := UpdateRequest(res, live, change)
	require.NoError(t, err)
	update := req.(*secretv1.UpdateSecretRequest)
	assert.Equal(t, "p1", update.GetProjectId())
	assert.Equal(t, "sec-1", update.GetSecretId())
	assert.Equal(t, "new", update.GetResource().GetDescription())
	assert.Equal(t, "3", update.GetResource().GetEtag())
	assert.Equal(t, []string{"description"}, update.GetUpdateMask().GetPaths())
}

func TestExportSecretCarriesMetadataOnly(t *testing.T) {
	doc, err := ExportResource(KindSecret,
		&secretv1.Secret{SecretId: "sec-1", Name: "api-token", Description: "d", Etag: "3"},
		Metadata{Name: "api-token", Project: "p"}, nil)

	require.NoError(t, err)
	assert.Contains(t, string(doc), "kind: Secret")
	assert.Contains(t, string(doc), "description: d")
	assert.NotContains(t, string(doc), "sec-1")
}
