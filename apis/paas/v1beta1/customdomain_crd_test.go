package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newCustomDomain(hostname string) *paasv1beta1.CustomDomain {
	return &paasv1beta1.CustomDomain{
		Name: "cd-1", Namespace: "default",
		Spec: paasv1beta1.CustomDomainSpec{
			ProjectID: "proj-1",
			Hostname:  hostname,
			TargetRef: paasv1beta1.CustomDomainTargetRef{Kind: "Application", Name: "web"},
		},
	}
}

func TestCustomDomainCRD_acceptsValidSpec(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newCustomDomain("www.example.com")))
}

func TestCustomDomainCRD_rejectsHostnameWithDisallowedCharacters(t *testing.T) {
	c := startCRDEnvtest(t)

	for _, hostname := range []string{"WWW.example.com", "a`) || Host(`b", "ex ample.com", "a_b.example.com", "*.example.com", ""} {
		require.Error(t, c.Create(context.Background(), newCustomDomain(hostname)), hostname)
	}
}

func TestCustomDomainCRD_rejectsHostnameChange(t *testing.T) {
	c := startCRDEnvtest(t)
	cd := newCustomDomain("www.example.com")
	require.NoError(t, c.Create(context.Background(), cd))

	cd.Spec.Hostname = "other.example.com"
	err := c.Update(context.Background(), cd)

	require.ErrorContains(t, err, "hostname is immutable")
}

func TestCustomDomainCRD_acceptsAFunctionTarget(t *testing.T) {
	c := startCRDEnvtest(t)
	cd := newCustomDomain("www.example.com")
	cd.Spec.TargetRef = paasv1beta1.CustomDomainTargetRef{Kind: "Function", Name: "fn-aaaaaaaaaa"}

	require.NoError(t, c.Create(context.Background(), cd))
}

func TestCustomDomainCRD_rejectsAnInvalidTargetRef(t *testing.T) {
	c := startCRDEnvtest(t)
	for name, ref := range map[string]paasv1beta1.CustomDomainTargetRef{
		"empty name":   {Kind: "Application"},
		"unknown kind": {Kind: "Job", Name: "job-aaaaaaaaaa"},
		"empty kind":   {Name: "web"},
	} {
		cd := newCustomDomain("www.example.com")
		cd.Spec.TargetRef = ref

		require.Error(t, c.Create(context.Background(), cd), name)
	}
}
