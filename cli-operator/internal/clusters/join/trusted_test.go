package join_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

type trustedAccount struct {
	name, registration, release, namespace, secret string
	clientIDPaths                                  [][]string
}

var trustedAccounts = []trustedAccount{
	{"database-backup-credentials-w3", "||database", "database-backup-credentials", "database", "database-admin-hydra-client",
		[][]string{{"hydra", "clientID"}}},
	// The service name tells Application Service which cluster calls.
	{"build-controller-w3", "build-w3||build", "build-controller", "build", "build-hydra-client",
		[][]string{{"hydra", "clientID"}, {"config", "registryToken", "clientID"}}},
	{"orchestrator-w3", "||orchestrator", "orchestrator", "paas-system", "orchestrator-notification-hydra-client",
		[][]string{{"notification", "hydraClientID"}}},
	{"function-trigger-dispatcher-w3", "||function", "function", "function", "function-trigger-dispatcher-hydra-client",
		[][]string{{"dispatcher", "hydra", "clientID"}}},
}

func bootstrapFile(f *fixture, release string) string {
	return filepath.Join(f.cfg.ValuesDir, "w3", "bootstrap", release+".yaml")
}

func bootstrapValue(t *testing.T, f *fixture, release string, path []string) any {
	t.Helper()
	raw, err := os.ReadFile(bootstrapFile(f, release))
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := yaml.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	for _, field := range path {
		fields, _ := value.(map[string]any)
		value = fields[field]
	}
	return value
}

func TestRun_RegistersTheClustersTrustedServiceAccounts(t *testing.T) {
	f := newFixture(t)

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusPass {
		t.Fatalf("trusted-services = %+v\n%s", c, f.log.String())
	}
	for _, a := range trustedAccounts {
		if got := f.iam.registered["sa-"+a.name]; got != a.registration {
			t.Errorf("%s registered as %q, want %q", a.name, got, a.registration)
		}
		if got := f.target.secretValue(t, a.namespace, a.secret, "secret"); got != f.iam.secret(a.name) {
			t.Errorf("%s: Secret = %q", a.name, got)
		}
		for _, path := range a.clientIDPaths {
			if got := bootstrapValue(t, f, a.release, path); got != clientID(a.name) {
				t.Errorf("%s %v = %v", a.release, path, got)
			}
		}
		if strings.Contains(f.log.String(), f.iam.secret(a.name)) {
			t.Errorf("the log holds the secret of %s", a.name)
		}
	}
	for _, c := range result.Checks {
		if strings.Contains(c.Detail, "s3cr3t") {
			t.Errorf("%s shows a secret: %s", c.Name, c.Detail)
		}
	}
	if len(f.iam.rotations) != 0 {
		t.Errorf("rotated new accounts: %v", f.iam.rotations)
	}
}

// A rotation cuts off whatever holds the old secret, so a run again must not.
func TestRun_ARerunRotatesNothingAndRegistersAgain(t *testing.T) {
	f := newFixture(t)
	f.run()
	clear(f.iam.registered)

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusPass {
		t.Fatalf("trusted-services = %+v", c)
	}
	if len(f.iam.rotations) != 0 {
		t.Errorf("rotated: %v", f.iam.rotations)
	}
	// Registering again repairs a run that stopped before it registered.
	if len(f.iam.registered) != len(trustedAccounts) {
		t.Errorf("registered = %v", f.iam.registered)
	}
}

func TestRun_RotatesWhenNoSecretCanBeRecovered(t *testing.T) {
	f := newFixture(t)
	// Created by a run that lost the secret before it stored it.
	f.iam.accounts["orchestrator-w3"] = 1

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusPass {
		t.Fatalf("trusted-services = %+v", c)
	}
	if strings.Join(f.iam.rotations, ",") != "orchestrator-w3" {
		t.Errorf("rotations = %v", f.iam.rotations)
	}
	if got := f.target.secretValue(t, "paas-system", "orchestrator-notification-hydra-client", "secret"); got != f.iam.secret("orchestrator-w3") {
		t.Errorf("Secret = %q", got)
	}
}

// A cluster wired by hand holds its client id in the installed release only.
func TestRun_KeepsACredentialTheInstalledReleaseHolds(t *testing.T) {
	f := newFixture(t)
	f.run()
	if err := os.RemoveAll(filepath.Join(f.cfg.ValuesDir, "w3", "bootstrap")); err != nil {
		t.Fatal(err)
	}
	f.releaseValues = map[string]string{
		"paas-system/orchestrator":             `{"notification":{"hydraClientID":"client-orchestrator-w3"}}`,
		"build/build-controller":               `{"hydra":{"clientID":"client-build-controller-w3"}}`,
		"database/database-backup-credentials": `{"hydra":{"clientID":"client-database-backup-credentials-w3"}}`,
		"function/function":                    `{"dispatcher":{"hydra":{"clientID":"client-function-trigger-dispatcher-w3"}}}`,
	}

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusPass {
		t.Fatalf("trusted-services = %+v", c)
	}
	if len(f.iam.rotations) != 0 {
		t.Errorf("rotated: %v", f.iam.rotations)
	}
	// Written back, or the next helmfile would drop it from the release.
	if got := bootstrapValue(t, f, "orchestrator", []string{"notification", "hydraClientID"}); got != "client-orchestrator-w3" {
		t.Errorf("bootstrap = %v", got)
	}
}

// Reading a failure as "holds nothing" would rotate a secret in use.
func TestRun_AReleaseThatCannotBeReadStopsTheStep(t *testing.T) {
	f := newFixture(t)
	f.run()
	if err := os.RemoveAll(filepath.Join(f.cfg.ValuesDir, "w3", "bootstrap")); err != nil {
		t.Fatal(err)
	}
	f.outputErr = errors.New("helm: Kubernetes cluster unreachable")

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "unreachable") {
		t.Fatalf("trusted-services = %+v", c)
	}
	if len(f.iam.rotations) != 0 {
		t.Errorf("rotated: %v", f.iam.rotations)
	}
}

func TestRun_KeepsTheOtherValuesOfABootstrapFile(t *testing.T) {
	f := newFixture(t)
	path := bootstrapFile(f, "build-controller")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("config:\n  registryHost: registry.example.com\nextra: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	f.run()

	for _, want := range []struct {
		path  []string
		value any
	}{
		{[]string{"config", "registryHost"}, "registry.example.com"},
		{[]string{"extra"}, true},
		{[]string{"config", "registryToken", "clientID"}, "client-build-controller-w3"},
	} {
		if got := bootstrapValue(t, f, "build-controller", want.path); got != want.value {
			t.Errorf("%v = %v", want.path, got)
		}
	}
}

func TestRun_OnlyAHumanOperatorRegistersAndAutomationContinuesAfterOne(t *testing.T) {
	for name, caller := range map[string]func(*fakeIAM){
		"automation":      (*fakeIAM).asAutomation,
		"not an operator": func(i *fakeIAM) { i.notOperator = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			caller(f.iam)

			first := f.run()

			c := checkNamed(t, first, "trusted-services")
			if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "human Operator") {
				t.Fatalf("trusted-services = %+v", c)
			}
			if changed := f.iam.changed(); len(changed) != 0 {
				t.Errorf("changed IAM: %v", changed)
			}
			if c := checkNamed(t, first, "components-again"); c.Status != preflight.StatusSkip {
				t.Errorf("components-again = %+v", c)
			}

			// A human Operator runs it, and the first caller runs it again.
			f.iam.whoAmIErr, f.iam.notOperator = nil, false
			f.run()
			before := len(f.iam.changed())
			caller(f.iam)
			again := f.run()

			c = checkNamed(t, again, "trusted-services")
			if c.Status != preflight.StatusPass || !strings.Contains(c.Detail, "not re-checked") {
				t.Fatalf("trusted-services = %+v", c)
			}
			if len(f.iam.changed()) != before {
				t.Errorf("changed IAM: %v", f.iam.changed()[before:])
			}
		})
	}
}

// An outage says nothing about who the caller is.
func TestRun_AFailedWhoAmIStopsTheStep(t *testing.T) {
	f := newFixture(t)
	f.run()
	f.iam.whoAmIErr = status.Error(codes.Unavailable, "iam-admin is down")

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "iam-admin is down") {
		t.Fatalf("trusted-services = %+v", c)
	}
}

// A credential whose registration failed is not taken for a finished one.
func TestRun_AFailedRegistrationLeavesNoClientID(t *testing.T) {
	f := newFixture(t)
	f.iam.registerErr = errors.New("registry write failed")

	result := f.run()

	if c := checkNamed(t, result, "trusted-services"); c.Status != preflight.StatusFail {
		t.Fatalf("trusted-services = %+v", c)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.ValuesDir, "w3", "bootstrap")); !os.IsNotExist(err) {
		t.Errorf("wrote a client id: %v", err)
	}
}

func TestRun_AppliesTheHelmfileAgainAndRestartsForANewSecret(t *testing.T) {
	f := newFixture(t)

	result := f.run()

	if c := checkNamed(t, result, "components-again"); c.Status != preflight.StatusPass {
		t.Fatalf("components-again = %+v\n%s", c, f.log.String())
	}
	syncs := 0
	for _, c := range f.commands {
		if strings.Contains(strings.Join(c.Args, " "), "workload-cluster.yaml.gotmpl sync") {
			syncs++
		}
	}
	if syncs != 2 {
		t.Errorf("syncs = %d, want one before and one after the registration", syncs)
	}
	versions := map[string]string{}
	for _, s := range workloadDeployments {
		versions[s.name] = restartAnnotation(f, s)
		if versions[s.name] == "" {
			t.Errorf("%s has no restart annotation", s.name)
		}
	}

	f.run()

	for _, s := range workloadDeployments {
		if got := restartAnnotation(f, s); got != versions[s.name] {
			t.Errorf("%s would restart without a new secret: %q then %q", s.name, versions[s.name], got)
		}
	}
}

// build-controller is not waited for by the helmfile.
func TestRun_WaitsForTheDeploymentsThatHoldAClient(t *testing.T) {
	f := newFixture(t)
	f.target.notReady["Deployment/build/build-controller"] = true

	result := f.run()

	if c := checkNamed(t, result, "components-again"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "build-controller") {
		t.Fatalf("components-again = %+v", c)
	}
}
