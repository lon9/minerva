package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/services/project"
)

// fakeTrustedServiceEndpointResolver is an in-memory double for
// project.TrustedServiceEndpointResolver.
type fakeTrustedServiceEndpointResolver struct {
	result         string
	err            error
	gotServiceName string
	calls          int
}

func (f *fakeTrustedServiceEndpointResolver) ResolveEndpoint(_ context.Context, serviceName string) (string, error) {
	f.calls++
	f.gotServiceName = serviceName
	if f.err != nil {
		return "", f.err
	}
	return f.result, nil
}

// fakeServiceOperatorNotifier (project.ServiceOperatorNotifier's test double)
// is declared once in service_enablement_service_test.go and shared here.

func TestNotificationServiceEnabler_ResolvesTheNotificationEndpointAndNotifiesIt(t *testing.T) {
	// Arrange
	endpoints := &fakeTrustedServiceEndpointResolver{result: "http://notification-worker.internal:8092"}
	notifier := &fakeServiceOperatorNotifier{}
	enabler := project.NewNotificationServiceEnabler(endpoints, notifier)

	// Act
	err := enabler.NotifyProjectCreated(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("NotifyProjectCreated: %v", err)
	}
	if endpoints.gotServiceName != "notification" {
		t.Fatalf("ResolveEndpoint called with service_name %q, want notification", endpoints.gotServiceName)
	}
	if notifier.gotEndpoint != "http://notification-worker.internal:8092" || notifier.gotProjectID != "proj-1" {
		t.Fatalf("NotifyProjectServiceEnabled called with endpoint=%q project=%q, want the resolved endpoint / proj-1", notifier.gotEndpoint, notifier.gotProjectID)
	}
}

func TestNotificationServiceEnabler_PropagatesResolveEndpointErrorWithoutNotifying(t *testing.T) {
	// Arrange
	wantErr := errors.New("iam platform admin unreachable")
	endpoints := &fakeTrustedServiceEndpointResolver{err: wantErr}
	notifier := &fakeServiceOperatorNotifier{}
	enabler := project.NewNotificationServiceEnabler(endpoints, notifier)

	// Act
	err := enabler.NotifyProjectCreated(context.Background(), "proj-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
	if notifier.calls != 0 {
		t.Fatalf("expected NotifyProjectServiceEnabled not to be called, but it was called %d times", notifier.calls)
	}
}

func TestNotificationServiceEnabler_PropagatesNotifyError(t *testing.T) {
	// Arrange
	wantErr := errors.New("notification-worker unreachable")
	endpoints := &fakeTrustedServiceEndpointResolver{result: "http://notification-worker.internal:8092"}
	notifier := &fakeServiceOperatorNotifier{err: wantErr}
	enabler := project.NewNotificationServiceEnabler(endpoints, notifier)

	// Act
	err := enabler.NotifyProjectCreated(context.Background(), "proj-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
}
