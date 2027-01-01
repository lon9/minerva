package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

type fakeAlertSource struct {
	alerts []project.FiringAlert
	err    error
}

func (f fakeAlertSource) Firing(context.Context) ([]project.FiringAlert, error) {
	return f.alerts, f.err
}

func newAlertsServer(t *testing.T, opts ...project.PlatformOption) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{}, opts...)
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func TestPlatformServer_ListFiringAlerts_ReturnsTheAlertsToAnOperator(t *testing.T) {
	// Arrange
	started := time.Date(2026, 11, 19, 1, 2, 3, 0, time.UTC)
	srv := newAlertsServer(t, project.WithAlertSource(fakeAlertSource{alerts: []project.FiringAlert{
		{Name: "EventbusConsumerStalled", Severity: "critical", Summary: "stalled", StartsAt: started},
	}}))
	req := withHeaders(&projectv1.ListFiringAlertsRequest{}, operatorHeaders())

	// Act
	resp, err := srv.ListFiringAlerts(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListFiringAlerts: %v", err)
	}
	got := resp.Alerts
	if len(got) != 1 || got[0].Name != "EventbusConsumerStalled" || got[0].Severity != "critical" ||
		got[0].Summary != "stalled" || !got[0].StartTime.AsTime().Equal(started) {
		t.Fatalf("alerts = %v", got)
	}
}

func TestPlatformServer_ListFiringAlerts_RejectsACallerWhoIsNotAnOperator(t *testing.T) {
	srv := newAlertsServer(t, project.WithAlertSource(fakeAlertSource{}))
	req := withHeaders(&projectv1.ListFiringAlertsRequest{}, trustedSystemServiceHeaders)

	_, err := srv.ListFiringAlerts(connecttest.WithRequest(t, context.Background(), req))

	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied (err=%v)", connect.CodeOf(err), err)
	}
}

func TestPlatformServer_ListFiringAlerts_IsUnimplementedWithoutASource(t *testing.T) {
	srv := newAlertsServer(t)
	req := withHeaders(&projectv1.ListFiringAlertsRequest{}, operatorHeaders())

	_, err := srv.ListFiringAlerts(connecttest.WithRequest(t, context.Background(), req))

	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}

func TestPlatformServer_ListFiringAlerts_ReportsAnUnreachableAlertmanagerAsUnavailable(t *testing.T) {
	srv := newAlertsServer(t, project.WithAlertSource(fakeAlertSource{err: errors.New("dial tcp: refused")}))
	req := withHeaders(&projectv1.ListFiringAlertsRequest{}, operatorHeaders())

	_, err := srv.ListFiringAlerts(connecttest.WithRequest(t, context.Background(), req))

	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("code = %v, want Unavailable", connect.CodeOf(err))
	}
}
