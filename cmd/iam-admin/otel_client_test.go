package main

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/cmd/internal/cmdtest"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// TestDialOrganizationPlatformAdmin_RecordsClientSpan proves
// dialOrganizationPlatformAdmin's connection carries an OTel client
// StatsHandler (design doc 4/5章): without it, a CreateProject-triggered
// CheckMembership call would be invisible in traces even though the server
// side is instrumented, breaking the cross-service trace at this hop.
func TestDialOrganizationPlatformAdmin_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := cmdtest.InstallInMemoryTracerProvider(t)
	addr := cmdtest.StartOrganizationPlatformAdminServer(t)
	hydraPublicURL := cmdtest.HydraPublicURL(t)

	client, err := dialOrganizationPlatformAdmin(context.Background(), config{
		OrganizationPlatformAdminAddr: addr,
		HydraClientID:                 "client-id",
		HydraClientSecret:             "client-secret",
		HydraPublicURL:                hydraPublicURL,
	})
	if err != nil {
		t.Fatalf("dialOrganizationPlatformAdmin: %v", err)
	}

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{}); err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}

	// Assert
	if got := cmdtest.CountClientSpans(exporter); got == 0 {
		t.Fatal("expected at least one client span recorded for the CheckMembership call, got none")
	}
}

// TestDialServiceOperator_RecordsClientSpan proves dialServiceOperator's
// connection carries an OTel client StatsHandler: without it,
// InitializeServiceCatalog's DescribeCatalog call to a target service would
// be invisible in traces even though the server side is instrumented.
func TestDialServiceOperator_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := cmdtest.InstallInMemoryTracerProvider(t)
	addr := cmdtest.StartServiceOperatorServer(t)
	hydraPublicURL := cmdtest.HydraPublicURL(t)

	client, err := dialServiceOperator(context.Background(), config{
		HydraClientID:     "client-id",
		HydraClientSecret: "client-secret",
		HydraPublicURL:    hydraPublicURL,
	}, addr)
	if err != nil {
		t.Fatalf("dialServiceOperator: %v", err)
	}

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.DescribeCatalog(ctx, &serviceoperatorv1.DescribeCatalogRequest{}); err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}

	// Assert
	if got := cmdtest.CountClientSpans(exporter); got == 0 {
		t.Fatal("expected at least one client span recorded for the DescribeCatalog call, got none")
	}
}
