package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// SetOperatorNotificationRecipient (ADR-0126) decides who receives
// OPERATOR-scope notifications, so like the other identity-and-trust RPCs it
// stays behind a human Operator: an automation service account must not be
// able to enrol itself.

func TestPlatformServer_SetOperatorNotificationRecipient_PassesTheFlagToTheRegistryForAnOperator(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.SetOperatorNotificationRecipient(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.SetOperatorNotificationRecipientRequest{ServiceAccountId: "sa-9", Receives: true})))

	// Assert
	if err != nil {
		t.Fatalf("SetOperatorNotificationRecipient: %v", err)
	}
	if trusted.gotSetNotify == nil || trusted.gotSetNotify.serviceAccountID != "sa-9" || !trusted.gotSetNotify.receives {
		t.Errorf("registry call = %+v, want sa-9 / true", trusted.gotSetNotify)
	}
}

func TestPlatformServer_SetOperatorNotificationRecipient_DeniesATrustedSystemServiceAndDoesNotAct(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})
	req := trustedCaller(&iamv1.SetOperatorNotificationRecipientRequest{ServiceAccountId: "sa-automation", Receives: true})

	// Act
	_, err := s.SetOperatorNotificationRecipient(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	requireConnectCode(t, err, connect.CodePermissionDenied)
	if trusted.gotSetNotify != nil {
		t.Errorf("registry written to by a service account: %+v", trusted.gotSetNotify)
	}
}

func TestPlatformServer_SetOperatorNotificationRecipient_ReportsAnUnregisteredServiceAccountAsNotFound(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{setNotifyErr: repo.ErrNotFound}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.SetOperatorNotificationRecipient(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.SetOperatorNotificationRecipientRequest{ServiceAccountId: "sa-unknown", Receives: true})))

	// Assert
	requireConnectCode(t, err, connect.CodeNotFound)
}

func TestPlatformServer_ListTrustedSystemServices_ReportsTheNotificationFlag(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{listResult: []repo.TrustedSystemService{
		{ServiceAccountID: "sa-automation", ReceivesOperatorNotifications: true},
		{ServiceAccountID: "sa-internal"},
	}}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	resp, err := s.ListTrustedSystemServices(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListTrustedSystemServicesRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("ListTrustedSystemServices: %v", err)
	}
	got := map[string]bool{}
	for _, svc := range resp.GetTrustedSystemServices() {
		got[svc.GetServiceAccountId()] = svc.GetReceivesOperatorNotifications()
	}
	if !got["sa-automation"] || got["sa-internal"] {
		t.Errorf("flags = %v, want only sa-automation flagged", got)
	}
}
