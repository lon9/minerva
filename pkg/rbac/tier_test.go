package rbac_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func TestParseTier_RoundTripsWithString(t *testing.T) {
	for _, tier := range []rbac.Tier{rbac.TierReader, rbac.TierWriter, rbac.TierAdmin} {
		got, ok := rbac.ParseTier(tier.String())
		if !ok || got != tier {
			t.Fatalf("ParseTier(%q) = %v, %v; want %v, true", tier.String(), got, ok, tier)
		}
	}
}

func TestParseTier_RejectsUnknownString(t *testing.T) {
	if _, ok := rbac.ParseTier("bogus"); ok {
		t.Fatal("expected ParseTier(\"bogus\") to fail")
	}
}

func TestCatalog_PermissionSetForTier_IsCumulative(t *testing.T) {
	catalog, err := rbac.NewCatalog([]rbac.CatalogEntry{
		{PermissionKey: "a.read", BitIndex: 0, Tier: rbac.TierReader},
		{PermissionKey: "a.write", BitIndex: 1, Tier: rbac.TierWriter},
		{PermissionKey: "a.admin", BitIndex: 2, Tier: rbac.TierAdmin},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	reader := catalog.PermissionSetForTier(rbac.TierReader)
	if allowed, _ := catalog.Allows(reader, "a.read"); !allowed {
		t.Fatal("reader tier should include a.read")
	}
	if allowed, _ := catalog.Allows(reader, "a.write"); allowed {
		t.Fatal("reader tier should not include a.write")
	}

	writer := catalog.PermissionSetForTier(rbac.TierWriter)
	for _, key := range []string{"a.read", "a.write"} {
		if allowed, _ := catalog.Allows(writer, key); !allowed {
			t.Fatalf("writer tier should include %s", key)
		}
	}
	if allowed, _ := catalog.Allows(writer, "a.admin"); allowed {
		t.Fatal("writer tier should not include a.admin")
	}

	admin := catalog.PermissionSetForTier(rbac.TierAdmin)
	for _, key := range []string{"a.read", "a.write", "a.admin"} {
		if allowed, _ := catalog.Allows(admin, key); !allowed {
			t.Fatalf("admin tier should include %s", key)
		}
	}
}

func TestCatalog_PermissionSetForTier_ExcludesUnspecifiedTier(t *testing.T) {
	catalog, err := rbac.NewCatalog([]rbac.CatalogEntry{
		{PermissionKey: "a.legacy", BitIndex: 0, Tier: rbac.TierUnspecified},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	admin := catalog.PermissionSetForTier(rbac.TierAdmin)
	if allowed, _ := catalog.Allows(admin, "a.legacy"); allowed {
		t.Fatal("expected TierUnspecified entries to be excluded even at the admin tier")
	}
}
