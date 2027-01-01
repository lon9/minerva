package valkeykey_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/valkeykey"
)

func TestKeyIsServiceThenKindThenIDs(t *testing.T) {
	ns := valkeykey.Namespace("iam")

	require.Equal(t, "iam:effective_perms:p1:user:u1", ns.Key("effective_perms", "p1", "user", "u1"))
	require.Equal(t, "iam:effective_perms_projects", ns.Key("effective_perms_projects"))
}

// An ACL user may touch exactly the keys under its own name (ADR-0158).
func TestPatternIsTheWholeNamespace(t *testing.T) {
	require.Equal(t, "ai:*", valkeykey.Namespace("ai").Pattern())
}
