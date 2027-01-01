package main

import (
	"os"
	"strings"
	"testing"
)

// The checks on who may be bound and what may be delegated (IMP-24) are options
// of the Server, so leaving one out here would switch them off without failing
// anything else (ARCH-L02).
func TestIamAdminIsWiredWithItsDelegationGuards(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	for _, option := range []string{"admin.WithRoleBindingValidation(", "admin.WithTrustedServiceAccounts(", "admin.WithServiceGroups("} {
		if !strings.Contains(string(src), option) {
			t.Errorf("cmd/iam-admin no longer passes %s...)", option)
		}
	}
}
