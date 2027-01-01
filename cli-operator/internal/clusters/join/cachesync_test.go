package join_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

// ADR-0151: the pull-through cache of a cluster pulls from the Platform as an
// ordinary ServiceAccount of the registry's group, not a trusted system service.

const (
	cacheSyncAccount   = "registry-cache-sync-w3"
	cacheSyncNamespace = "registry-cache"
	cacheSyncSecret    = "registry-cache-sync-credentials"
	cacheSyncKey       = "sync-credentials.json"
	upstreamHost       = "registry.platform.test"
)

type syncCredentials map[string]struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func cacheCredentials(t *testing.T, f *fixture) syncCredentials {
	t.Helper()
	var got syncCredentials
	if err := json.Unmarshal([]byte(f.target.secretValue(t, cacheSyncNamespace, cacheSyncSecret, cacheSyncKey)), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRun_TheCacheSyncAccountJoinsTheRegistryGroupWithoutBeingTrusted(t *testing.T) {
	f := newFixture(t)

	result := f.run()

	if c := checkNamed(t, result, "cache-sync"); c.Status != preflight.StatusPass {
		t.Fatalf("cache-sync = %+v\n%s", c, f.log.String())
	}
	if got := f.iam.groupMembers["registry"]; len(got) != 1 || got[0] != "sa-"+cacheSyncAccount {
		t.Errorf("registry group = %v", got)
	}
	if _, trusted := f.iam.registered["sa-"+cacheSyncAccount]; trusted {
		t.Error("the cache sync account was registered as a trusted system service")
	}
}

func TestRun_TheCacheSyncCredentialsAreKeyedByTheUpstreamHost(t *testing.T) {
	f := newFixture(t)

	f.run()

	entry, ok := cacheCredentials(t, f)[upstreamHost]
	if !ok {
		t.Fatalf("no entry for %s: %v", upstreamHost, cacheCredentials(t, f))
	}
	if entry.Username != clientID(cacheSyncAccount) || entry.Password != f.iam.secret(cacheSyncAccount) {
		t.Errorf("entry = %+v", entry)
	}
	if strings.Contains(f.log.String(), f.iam.secret(cacheSyncAccount)) {
		t.Error("the log holds the secret")
	}
}

func TestRun_ARerunKeepsTheCacheSyncSecretAndJoinsAgain(t *testing.T) {
	f := newFixture(t)
	f.run()
	f.iam.groupMembers = map[string][]string{}

	result := f.run()

	if c := checkNamed(t, result, "cache-sync"); c.Status != preflight.StatusPass {
		t.Fatalf("cache-sync = %+v", c)
	}
	for _, name := range f.iam.rotations {
		if name == cacheSyncAccount {
			t.Error("a rerun rotated the cache sync secret, which cuts the running cache off")
		}
	}
	if len(f.iam.groupMembers["registry"]) != 1 {
		t.Errorf("registry group = %v, want the account again", f.iam.groupMembers["registry"])
	}
}

func TestRun_AnAutomationCallerNeedsTheCacheSyncCredentialsToBeInPlace(t *testing.T) {
	f := newFixture(t)
	f.run()
	f.iam.asAutomation()

	result := f.run()

	if c := checkNamed(t, result, "cache-sync"); c.Status != preflight.StatusPass {
		t.Fatalf("cache-sync = %+v", c)
	}

	fresh := newFixture(t)
	fresh.iam.asAutomation()
	failed := fresh.run()
	if c := checkNamed(t, failed, "cache-sync"); c.Status == preflight.StatusPass {
		t.Fatalf("cache-sync passed with no credentials: %+v", c)
	}
}
