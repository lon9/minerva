package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newRelease(mutate func(*paasv1beta1.ReleaseSpec)) *paasv1beta1.Release {
	r := &paasv1beta1.Release{
		Name: "rel-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.ReleaseSpec{
			ApplicationRef: "app-abcdefghij",
			BuildRef:       "bld-abcdefghij",
			Container:      paasv1beta1.ContainerSpec{Port: 8080},
			RolloutStrategy: paasv1beta1.RolloutStrategy{
				Type: paasv1beta1.RolloutRollingUpdate,
			},
		},
	}
	if mutate != nil {
		mutate(&r.Spec)
	}
	return r
}

func TestReleaseCRD_acceptsRollingUpdateWithPort(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newRelease(nil)))
}

func TestReleaseCRD_acceptsCanaryWithStepsAndAnalysis(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{
			Type:        paasv1beta1.RolloutCanary,
			CanarySteps: []paasv1beta1.CanaryStep{{Weight: 10}, {Weight: 50}},
			Analysis:    &paasv1beta1.RolloutAnalysis{Enabled: true, Profile: "default"},
		}
	})

	require.NoError(t, c.Create(context.Background(), r))
}

func TestReleaseCRD_rejectsCanaryWithoutSteps(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary}
	})

	err := c.Create(context.Background(), r)

	require.ErrorContains(t, err, "canarySteps is required when type is Canary")
}

func TestReleaseCRD_rejectsCanaryStepsOnRollingUpdate(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy.CanarySteps = []paasv1beta1.CanaryStep{{Weight: 10}}
	})

	err := c.Create(context.Background(), r)

	require.ErrorContains(t, err, "canarySteps is only allowed when type is Canary")
}

func TestReleaseCRD_rejectsBlueGreenStrategy(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(func(s *paasv1beta1.ReleaseSpec) { s.RolloutStrategy.Type = "BlueGreen" })

	require.Error(t, c.Create(context.Background(), r))
}

func TestReleaseCRD_rejectsCanaryWeightOutOfRange(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{
			Type:        paasv1beta1.RolloutCanary,
			CanarySteps: []paasv1beta1.CanaryStep{{Weight: 101}},
		}
	})

	require.Error(t, c.Create(context.Background(), r))
}

func TestReleaseCRD_rejectsPortOutOfRange(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 70000 })

	require.Error(t, c.Create(context.Background(), r))
}

func TestReleaseCRD_rejectsSpecUpdate(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(nil)
	require.NoError(t, c.Create(context.Background(), r))

	r.Spec.Container.Port = 9090
	err := c.Update(context.Background(), r)

	require.ErrorContains(t, err, "spec is immutable")
}

func TestReleaseCRD_rejectsUnknownPhase(t *testing.T) {
	c := startCRDEnvtest(t)
	r := newRelease(nil)
	require.NoError(t, c.Create(context.Background(), r))

	r.Status.Phase = "Weird"
	err := c.Status().Update(context.Background(), r)

	require.Error(t, err)
}
