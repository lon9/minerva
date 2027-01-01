package stackvalues

// The Valkey release is shared by IAM and AI (ADR-0158): each has its own ACL
// user, and moving either to its own instance is a change to its settings only.

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/valkeykey"
)

func TestSharedValkeySeparatesItsClients(t *testing.T) {
	_, v := execRelease(t, "valkey")
	users, _ := lookupAny(v, "auth.users").([]any)
	rules := map[string]string{}
	for _, u := range users {
		m, _ := u.(map[string]any)
		name := fmt.Sprint(m["name"])
		rules[name] = fmt.Sprint(m["commands"])
		// Every user reaches its own namespace and nothing else (pkg/valkeykey).
		if got, want := fmt.Sprint(m["keys"]), "["+valkeykey.Namespace(name).Pattern()+"]"; got != want {
			t.Errorf("%s user keys = %s, want %s", name, got, want)
		}
	}
	for _, ns := range []valkeykey.Namespace{valkeykey.IAM, valkeykey.AI} {
		if rules[string(ns)] == "" {
			t.Errorf("no ACL user for %s", ns)
		}
	}
	if got := rules["ai"]; !strings.HasPrefix(got, "-@all ") || strings.Contains(got, "scan") {
		t.Errorf("ai user commands = %q, want an allowlist without key listing", got)
	}
}

func TestIAMConnectsToValkeyAsItsOwnUser(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "pre_install_valkey()") {
		t.Error("stack.sh does not create the Valkey user Secrets")
	}
	for _, release := range []string{"iam-authz", "iam-admin"} {
		_, v := execRelease(t, release)
		if lookup(v, "valkey.username") != "iam" || lookup(v, "valkey.passwordSecretName") != "valkey-user-iam" {
			t.Errorf("%s does not connect as the iam user", release)
		}
	}
}
