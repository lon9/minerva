package join_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

// failsAt is a run that stops at step: it fails, and no later step runs.
func (f *fixture) failsAt(t *testing.T, step string) {
	t.Helper()
	result := f.run()
	at := slices.Index(implementedSteps, step)
	if at < 0 {
		t.Fatalf("no step %q", step)
	}
	if c := checkNamed(t, result, step); c.Status != preflight.StatusFail {
		t.Fatalf("%s = %+v, want a failure\n%s", step, c, f.log.String())
	}
	for _, later := range implementedSteps[at+1:] {
		if c := checkNamed(t, result, later); c.Status != preflight.StatusSkip {
			t.Errorf("%s = %+v, want not run", later, c)
		}
	}
}

func TestRun_ARerunFinishesAfterTheNetworkHookFailed(t *testing.T) {
	f := newFixture(t)
	f.cfg.NetworkAdmission = clusterconfig.NetworkAdmission{Mode: clusterconfig.AdmissionHook, Hook: "/hooks/open-network"}
	f.fail["open-network"] = errors.New("exit status 1")
	f.failsAt(t, "network")

	delete(f.fail, "open-network")
	f.passed(t)
}

// The certificate goes to two Secrets: a run may stop between them.
func TestRun_ARerunFinishesAHalfDeliveredCertificate(t *testing.T) {
	f := newFixture(t)
	delivered := key("Secret", "iam", "iam-nodeagent-backend-tls")
	refused := key("Secret", "traefik", "otlp-client-tls")
	f.target.applyErr[refused] = errors.New("connection reset")
	f.failsAt(t, "mtls")
	if _, ok := f.target.objects[delivered]; !ok {
		t.Fatalf("the first Secret was not delivered: %v", f.world.changes)
	}

	delete(f.target.applyErr, refused)
	f.passed(t)

	if got := f.target.secretValue(t, "traefik", "otlp-client-tls", "tls.crt"); got != "workload-client-w3 tls.crt" {
		t.Errorf("tls.crt = %q", got)
	}
}

// What was registered before the failure is in use by nothing yet, but its
// secret must still hold: only the account that never got a client id in the
// values is rotated.
func TestRun_ARerunRotatesOnlyTheAccountWhoseRegistrationFailed(t *testing.T) {
	f := newFixture(t)
	refused := trustedAccounts[1].name
	f.iam.registerErr = errors.New("registry write failed")
	f.iam.registerRefused = refused
	f.failsAt(t, "trusted-services")

	f.iam.registerErr = nil
	f.passed(t)

	if !slices.Equal(f.iam.rotations, []string{refused}) {
		t.Errorf("rotations = %v, want only %s", f.iam.rotations, refused)
	}
	if len(f.iam.registered) != len(trustedAccounts) {
		t.Errorf("registered = %v", f.iam.registered)
	}
}

// The components of the second apply may hold their secrets already.
func TestRun_ARerunAfterTheSecondApplyFailedRotatesNothing(t *testing.T) {
	f := newFixture(t)
	f.target.notReady["Deployment/build/build-controller"] = true
	f.failsAt(t, "components-again")

	delete(f.target.notReady, "Deployment/build/build-controller")
	f.passed(t)

	if len(f.iam.rotations) != 0 {
		t.Errorf("rotated: %v", f.iam.rotations)
	}
	for _, s := range workloadDeployments {
		if restartAnnotation(f, s) == "" {
			t.Errorf("%s has no restart annotation", s.name)
		}
	}
}
