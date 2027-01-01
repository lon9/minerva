package tokenverify_test

import (
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/rbac"
)

func TestVerifier_VerifyIdentity_reportsIsOperatorForUserToken(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		extClaims(c)["is_operator"] = true
	})

	// Act
	identity, err := v.VerifyIdentity(token)

	// Assert
	if err != nil {
		t.Fatalf("VerifyIdentity: %v", err)
	}
	if !identity.IsOperator {
		t.Error("IsOperator = false, want true")
	}
	if identity.Principal != (rbac.Principal{Type: rbac.PrincipalUser, ID: "user-123"}) {
		t.Errorf("Principal = %+v, want user user-123", identity.Principal)
	}
}

func TestVerifier_VerifyIdentity_reportsTrustedSystemServiceAndServiceName(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "sa-1"
		ext["trusted_system_service"] = true
		ext["service_name"] = "project"
	})

	// Act
	identity, err := v.VerifyIdentity(token)

	// Assert
	if err != nil {
		t.Fatalf("VerifyIdentity: %v", err)
	}
	if !identity.TrustedSystemService {
		t.Error("TrustedSystemService = false, want true")
	}
	if identity.ServiceName != "project" {
		t.Errorf("ServiceName = %q, want %q", identity.ServiceName, "project")
	}
	if identity.IsOperator {
		t.Error("IsOperator = true for a service account, want false")
	}
}

func TestVerifier_VerifyIdentity_absentClaimsAreFalseAndEmpty(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, nil)

	// Act
	identity, err := v.VerifyIdentity(token)

	// Assert
	if err != nil {
		t.Fatalf("VerifyIdentity: %v", err)
	}
	if identity.IsOperator || identity.TrustedSystemService || identity.ServiceName != "" {
		t.Errorf("identity = %+v, want all platform status fields zero", identity)
	}
}

func TestVerifier_VerifyIdentity_wrongTypedClaimsAreFalseNotAnError(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(ext map[string]any)
	}{
		{"is_operator as string", func(e map[string]any) { e["is_operator"] = "true" }},
		{"is_operator as number", func(e map[string]any) { e["is_operator"] = 1 }},
		{"is_operator as null", func(e map[string]any) { e["is_operator"] = nil }},
		{"trusted_system_service as string", func(e map[string]any) {
			e["principal_type"] = "service_account"
			e["trusted_system_service"] = "yes"
		}},
		{"service_name as number", func(e map[string]any) {
			e["principal_type"] = "service_account"
			e["trusted_system_service"] = true
			e["service_name"] = 42
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			key := mustGenerateRSAKey(t)
			v := newTestVerifier(&key.PublicKey)
			token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) { tc.mutate(extClaims(c)) })

			// Act
			identity, err := v.VerifyIdentity(token)

			// Assert
			if err != nil {
				t.Fatalf("VerifyIdentity: %v, want the malformed status claim treated as false", err)
			}
			if identity.IsOperator {
				t.Error("IsOperator = true, want false")
			}
			if identity.ServiceName != "" {
				t.Errorf("ServiceName = %q, want empty", identity.ServiceName)
			}
			if tc.name == "service_name as number" && !identity.TrustedSystemService {
				t.Error("TrustedSystemService = false, want true (only service_name was malformed)")
			}
			if tc.name == "trusted_system_service as string" && identity.TrustedSystemService {
				t.Error("TrustedSystemService = true, want false")
			}
		})
	}
}

func TestVerifier_VerifyIdentity_serviceNameWithoutTrustedFlagIsNotReturned(t *testing.T) {
	// Arrange: ADR-0049 - service_name alone must never be trusted, since a
	// tenant can name its own service account anything.
	key := mustGenerateRSAKey(t)
	v := newTestVerifier(&key.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		ext := extClaims(c)
		ext["principal_type"] = "service_account"
		ext["principal_id"] = "tenant-sa"
		ext["service_name"] = "project"
	})

	// Act
	identity, err := v.VerifyIdentity(token)

	// Assert
	if err != nil {
		t.Fatalf("VerifyIdentity: %v", err)
	}
	if identity.ServiceName != "" {
		t.Errorf("ServiceName = %q, want empty without trusted_system_service", identity.ServiceName)
	}
	if identity.TrustedSystemService {
		t.Error("TrustedSystemService = true, want false")
	}
}

func TestVerifier_VerifyIdentity_statusFlagsAreOnlyHonoredForTheirPrincipalType(t *testing.T) {
	tests := []struct {
		name          string
		principalType string
		flag          string
	}{
		{"is_operator on a service account", "service_account", "is_operator"},
		{"trusted_system_service on a user", "user", "trusted_system_service"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			key := mustGenerateRSAKey(t)
			v := newTestVerifier(&key.PublicKey)
			token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
				ext := extClaims(c)
				ext["principal_type"] = tc.principalType
				ext[tc.flag] = true
				ext["service_name"] = "project"
			})

			// Act
			identity, err := v.VerifyIdentity(token)

			// Assert
			if err != nil {
				t.Fatalf("VerifyIdentity: %v", err)
			}
			if identity.IsOperator || identity.TrustedSystemService || identity.ServiceName != "" {
				t.Errorf("identity = %+v, want no status for a mismatched principal type", identity)
			}
		})
	}
}

func TestVerifier_VerifyIdentity_propagatesVerificationFailure(t *testing.T) {
	// Arrange
	key := mustGenerateRSAKey(t)
	other := mustGenerateRSAKey(t)
	v := newTestVerifier(&other.PublicKey)
	token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
		extClaims(c)["is_operator"] = true
	})

	// Act
	identity, err := v.VerifyIdentity(token)

	// Assert
	if err == nil {
		t.Fatal("VerifyIdentity accepted a token signed by the wrong key")
	}
	if identity.IsOperator {
		t.Error("IsOperator = true alongside a verification error")
	}
}

func TestVerifier_VerifyIdentity_reportsTheTokensClientID(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*jwt.MapClaims)
		want   string
	}{
		{"a user token", func(c *jwt.MapClaims) { (*c)["client_id"] = "web-console" }, "web-console"},
		{"a service account token", func(c *jwt.MapClaims) {
			ext := extClaims(c)
			ext["principal_type"] = "service_account"
			ext["principal_id"] = "sa-1"
			(*c)["client_id"] = "sa-client"
		}, "sa-client"},
		{"a token without the claim", nil, ""},
		{"a claim that is not a string", func(c *jwt.MapClaims) { (*c)["client_id"] = 42 }, ""},
		{"a claim nested under ext is not the client's", func(c *jwt.MapClaims) { extClaims(c)["client_id"] = "spoofed" }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			key := mustGenerateRSAKey(t)
			v := newTestVerifier(&key.PublicKey)
			token := signedToken(t, jwt.SigningMethodRS256, key, tt.mutate)

			// Act
			identity, err := v.VerifyIdentity(token)

			// Assert
			if err != nil {
				t.Fatalf("VerifyIdentity: %v", err)
			}
			if identity.ClientID != tt.want {
				t.Errorf("ClientID = %q, want %q", identity.ClientID, tt.want)
			}
		})
	}
}

func TestVerifier_VerifyIdentity_reportsServiceGroupOnlyForTrustedSystemServices(t *testing.T) {
	for _, tc := range []struct {
		name      string
		trusted   bool
		wantGroup string
	}{
		{"trusted service keeps its group", true, "database"},
		{"service_group alone is never trusted", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			key := mustGenerateRSAKey(t)
			v := newTestVerifier(&key.PublicKey)
			token := signedToken(t, jwt.SigningMethodRS256, key, func(c *jwt.MapClaims) {
				ext := extClaims(c)
				ext["principal_type"] = "service_account"
				ext["principal_id"] = "sa-1"
				ext["trusted_system_service"] = tc.trusted
				ext["service_group"] = "database"
			})

			// Act
			identity, err := v.VerifyIdentity(token)

			// Assert
			if err != nil {
				t.Fatalf("VerifyIdentity: %v", err)
			}
			if identity.ServiceGroup != tc.wantGroup {
				t.Errorf("ServiceGroup = %q, want %q", identity.ServiceGroup, tc.wantGroup)
			}
		})
	}
}
