package seaweedfschart

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// iam.example.json is the template operators copy into the seaweedfs-s3
// Secret as iam.json. It must keep the shape the STS integration test
// (services/storage/seaweedfs/sts_issuer_test.go) proves works, and must never
// ship a usable signing key.

type iamConfig struct {
	STS struct {
		Issuer     string `json:"issuer"`
		SigningKey string `json:"signingKey"`
	} `json:"sts"`
	Policy struct {
		DefaultEffect string `json:"defaultEffect"`
	} `json:"policy"`
	Roles []struct {
		RoleName         string   `json:"roleName"`
		RoleARN          string   `json:"roleArn"`
		AttachedPolicies []string `json:"attachedPolicies"`
		TrustPolicy      struct {
			Statement []struct {
				Principal struct {
					AWS string `json:"AWS"`
				} `json:"Principal"`
			} `json:"Statement"`
		} `json:"trustPolicy"`
	} `json:"roles"`
	Policies []struct {
		Name string `json:"name"`
	} `json:"policies"`
}

func loadIAMExample(t *testing.T) iamConfig {
	t.Helper()
	raw, err := os.ReadFile("iam.example.json")
	if err != nil {
		t.Fatalf("read iam.example.json: %v", err)
	}
	var cfg iamConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("iam.example.json is not valid JSON: %v", err)
	}
	return cfg
}

func TestIAMExample_DefinesTenantAccessRoleWithAttachedPolicy(t *testing.T) {
	// Arrange
	cfg := loadIAMExample(t)

	// Act
	var found bool
	for _, role := range cfg.Roles {
		if role.RoleName != "TenantAccess" {
			continue
		}
		found = true
		if role.RoleARN != "arn:aws:iam::role/TenantAccess" {
			t.Errorf("roleArn = %q, want arn:aws:iam::role/TenantAccess", role.RoleARN)
		}
		if len(role.AttachedPolicies) != 1 {
			t.Fatalf("attachedPolicies = %v, want exactly one", role.AttachedPolicies)
		}
		var attached bool
		for _, p := range cfg.Policies {
			attached = attached || p.Name == role.AttachedPolicies[0]
		}
		// Assert
		if !attached {
			t.Errorf("attached policy %q is not defined in policies", role.AttachedPolicies[0])
		}
	}
	if !found {
		t.Fatal("role TenantAccess not defined")
	}
}

func TestIAMExample_DeniesByDefaultAndUsesMinervaIssuer(t *testing.T) {
	// Arrange
	cfg := loadIAMExample(t)

	// Assert
	if cfg.Policy.DefaultEffect != "Deny" {
		t.Errorf("policy.defaultEffect = %q, want Deny", cfg.Policy.DefaultEffect)
	}
	if cfg.STS.Issuer != "minerva-storage" {
		t.Errorf("sts.issuer = %q, want minerva-storage", cfg.STS.Issuer)
	}
}

func TestIAMExample_SigningKeyIsAnObviousPlaceholder(t *testing.T) {
	// Arrange
	cfg := loadIAMExample(t)

	// Assert: a copy-pasted example must not become a working production key.
	if !strings.HasPrefix(cfg.STS.SigningKey, "REPLACE_") {
		t.Errorf("sts.signingKey = %q, want a REPLACE_... placeholder", cfg.STS.SigningKey)
	}
}

// The S3 gateway that serves STS is published to browsers (ADR-0101). The role
// carries s3:* on every bucket and a session policy is the only narrowing, so a
// trust policy of Principal "*" lets a read-only session credential assume the
// role again and escape its bucket. Only the admin identity (the one
// storage-admin signs with, named "admin" in s3.json) may assume it.
func TestIAMExample_TrustPolicyAdmitsOnlyTheStorageAdminIdentity(t *testing.T) {
	// Arrange
	cfg := loadIAMExample(t)

	// Act / Assert
	for _, role := range cfg.Roles {
		if role.RoleName != "TenantAccess" {
			continue
		}
		if len(role.TrustPolicy.Statement) != 1 {
			t.Fatalf("trust statements = %d, want exactly one", len(role.TrustPolicy.Statement))
		}
		if got, want := role.TrustPolicy.Statement[0].Principal.AWS, "arn:aws:iam::000000000000:user/admin"; got != want {
			t.Fatalf("trust Principal = %q, want %q (never \"*\")", got, want)
		}
		return
	}
	t.Fatal("TenantAccess role not found")
}
