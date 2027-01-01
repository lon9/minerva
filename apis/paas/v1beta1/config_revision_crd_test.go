package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newConfigRevision(mutate func(*paasv1beta1.ConfigRevisionSpec)) *paasv1beta1.ConfigRevision {
	cr := &paasv1beta1.ConfigRevision{
		Name: "web-1", Namespace: "default",
		Spec: paasv1beta1.ConfigRevisionSpec{
			ConfigName: "web",
			Revision:   1,
			Data:       map[string]string{"LOG_LEVEL": "info"},
		},
	}
	if mutate != nil {
		mutate(&cr.Spec)
	}
	return cr
}

func TestConfigRevisionCRD_acceptsDataOnlyRevision(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newConfigRevision(nil)))
}

func TestConfigRevisionCRD_acceptsSecretNameWithRefs(t *testing.T) {
	c := startCRDEnvtest(t)
	cr := newConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.SecretName = "web-1-secret"
		s.SecretRefs = []paasv1beta1.SecretRef{{Name: "DB_PASSWORD", Secret: "db-password", Version: 1}}
	})

	require.NoError(t, c.Create(context.Background(), cr))
}

func TestConfigRevisionCRD_rejectsSecretRefsWithoutSecretName(t *testing.T) {
	c := startCRDEnvtest(t)
	cr := newConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.SecretRefs = []paasv1beta1.SecretRef{{Name: "DB_PASSWORD", Secret: "db-password", Version: 1}}
	})

	err := c.Create(context.Background(), cr)

	require.ErrorContains(t, err, "secretName is required when secretRefs is set")
}

func TestConfigRevisionCRD_rejectsEmptyConfigName(t *testing.T) {
	c := startCRDEnvtest(t)
	cr := newConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) { s.ConfigName = "" })

	require.Error(t, c.Create(context.Background(), cr))
}

func TestConfigRevisionCRD_rejectsRevisionBelowOne(t *testing.T) {
	c := startCRDEnvtest(t)
	cr := newConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) { s.Revision = 0 })

	require.Error(t, c.Create(context.Background(), cr))
}

func TestConfigRevisionCRD_rejectsSpecUpdate(t *testing.T) {
	c := startCRDEnvtest(t)
	cr := newConfigRevision(nil)
	require.NoError(t, c.Create(context.Background(), cr))

	cr.Spec.Data = map[string]string{"LOG_LEVEL": "debug"}
	err := c.Update(context.Background(), cr)

	require.ErrorContains(t, err, "spec is immutable")
}
