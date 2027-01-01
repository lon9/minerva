package iam

import (
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func TestParsePrincipal_KnownTypes(t *testing.T) {
	// Arrange
	cases := map[string]iamv1.PrincipalType{
		"user":            iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
		"service_account": iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT,
		"group":           iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP,
	}

	for typeStr, want := range cases {
		// Act
		got, err := parsePrincipal(typeStr, "p1")

		// Assert
		if err != nil {
			t.Fatalf("parsePrincipal(%q): %v", typeStr, err)
		}
		if got.PrincipalType != want || got.PrincipalId != "p1" {
			t.Errorf("parsePrincipal(%q) = %+v, want type %v id p1", typeStr, got, want)
		}
	}
}

func TestParsePrincipal_UnknownTypeReturnsError(t *testing.T) {
	// Act
	_, err := parsePrincipal("robot", "p1")

	// Assert
	if err == nil {
		t.Fatal("parsePrincipal(\"robot\", ...): want error, got nil")
	}
}

func TestFormatPrincipalType_KnownTypes(t *testing.T) {
	// Arrange
	cases := map[iamv1.PrincipalType]string{
		iamv1.PrincipalType_PRINCIPAL_TYPE_USER:            "user",
		iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT: "service_account",
		iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP:           "group",
	}

	for pt, want := range cases {
		// Act & Assert
		if got := formatPrincipalType(pt); got != want {
			t.Errorf("formatPrincipalType(%v) = %q, want %q", pt, got, want)
		}
	}
}

func TestFormatPrincipalType_UnspecifiedFallsBackToProtoString(t *testing.T) {
	// Act
	got := formatPrincipalType(iamv1.PrincipalType_PRINCIPAL_TYPE_UNSPECIFIED)

	// Assert
	if got == "" {
		t.Error("formatPrincipalType(UNSPECIFIED) = \"\", want a non-empty fallback")
	}
}
