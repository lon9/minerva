package valkeychart

import (
	"strings"
	"testing"
)

// With users listed, the server is shared: each service gets its own user that
// reaches only its own keys, and nothing but a probe runs without a password.
func TestSharedInstanceUsesOneACLUserPerService(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["auth.users[0].name"] = "iam"
	sets["auth.users[0].passwordSecretName"] = "valkey-user-iam"
	sets["auth.users[0].keys[0]"] = "iam:*"
	sets["auth.users[0].commands"] = "+@all -@admin -@dangerous"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		"--aclfile",
		"user default on nopass -@all +ping",
		"user iam on #%s resetkeys ~iam:* resetchannels +@all -@admin -@dangerous",
		"name: valkey-user-iam",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart does not contain %q", want)
		}
	}
}

func TestAUserMustNameItsKeysAndPassword(t *testing.T) {
	for _, missing := range []string{"passwordSecretName", "keys[0]", "commands"} {
		sets := baseSets()
		for k, v := range map[string]string{"name": "iam", "passwordSecretName": "s", "keys[0]": "a*", "commands": "+get"} {
			if k != missing {
				sets["auth.users[0]."+k] = v
			}
		}
		if out, err := helmTemplate(sets); err == nil {
			t.Errorf("without %s the chart rendered:\n%s", missing, out)
		}
	}
}

func TestNoUsersLeavesTheInstanceUnchanged(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(out, "aclfile") {
		t.Error("an ACL file is configured without any user")
	}
}
