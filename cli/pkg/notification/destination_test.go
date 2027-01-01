package notification_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

type fakeDestinationServer struct {
	notificationv1.UnimplementedNotificationServiceServer
	created *notificationv1.CreateDestinationRequest
	updated *notificationv1.UpdateDestinationRequest
	deleted *notificationv1.DeleteDestinationRequest
	tested  *notificationv1.TestDestinationRequest
	test    *notificationv1.TestDestinationResponse
}

var existingDestinations = []*notificationv1.Destination{
	{DestinationId: "dest-1", Name: "ops", ProjectId: "p-1", WebhookHost: "hooks.slack.com", WebhookFingerprint: "ab12",
		Channel: notificationv1.DestinationChannel_DESTINATION_CHANNEL_SLACK, MinSeverity: notificationv1.Severity_SEVERITY_ERROR,
		Enabled: false, DisabledReason: "5 consecutive failures", Etag: "d1"},
}

func (f *fakeDestinationServer) CreateDestination(_ context.Context, r *notificationv1.CreateDestinationRequest) (*notificationv1.CreateDestinationResponse, error) {
	f.created = r
	return &notificationv1.CreateDestinationResponse{Destination: &notificationv1.Destination{
		DestinationId: "dest-new", Name: r.Name, Channel: r.Channel, Enabled: true, WebhookHost: "discord.com"}}, nil
}

func (f *fakeDestinationServer) ListDestinations(context.Context, *notificationv1.ListDestinationsRequest) (*notificationv1.ListDestinationsResponse, error) {
	return &notificationv1.ListDestinationsResponse{Destinations: existingDestinations}, nil
}

func (f *fakeDestinationServer) GetDestination(_ context.Context, r *notificationv1.GetDestinationRequest) (*notificationv1.GetDestinationResponse, error) {
	return &notificationv1.GetDestinationResponse{Destination: existingDestinations[0]}, nil
}

func (f *fakeDestinationServer) UpdateDestination(_ context.Context, r *notificationv1.UpdateDestinationRequest) (*notificationv1.UpdateDestinationResponse, error) {
	f.updated = r
	return &notificationv1.UpdateDestinationResponse{Destination: existingDestinations[0]}, nil
}

func (f *fakeDestinationServer) DeleteDestination(_ context.Context, r *notificationv1.DeleteDestinationRequest) (*notificationv1.DeleteDestinationResponse, error) {
	f.deleted = r
	return &notificationv1.DeleteDestinationResponse{}, nil
}

func (f *fakeDestinationServer) TestDestination(_ context.Context, r *notificationv1.TestDestinationRequest) (*notificationv1.TestDestinationResponse, error) {
	f.tested = r
	return f.test, nil
}

func TestDestinationsCreate_ReadsTheWebhookURLFromAFileAndNeverEchoesIt(t *testing.T) {
	// Arrange
	const secret = "https://discord.com/api/webhooks/1/secret-token"
	path := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "create", "alerts",
		"--project", "p-1", "--channel", "discord", "--webhook-url-file", path,
		"--event-type-prefix", "database.", "--event-type-prefix", "build.", "--min-severity", "warning")

	// Assert
	if err != nil {
		t.Fatalf("create: %v\n%s", err, stdout.String())
	}
	r := fake.created
	if r.ProjectId != "p-1" || r.Name != "alerts" || r.Channel != notificationv1.DestinationChannel_DESTINATION_CHANNEL_DISCORD {
		t.Errorf("request = %v", r)
	}
	if r.WebhookUrl != secret {
		t.Errorf("webhook_url = %q, want the file content without the trailing newline", r.WebhookUrl)
	}
	if len(r.EventTypePrefixes) != 2 || r.MinSeverity != notificationv1.Severity_SEVERITY_WARNING {
		t.Errorf("filters = %v / %v", r.EventTypePrefixes, r.MinSeverity)
	}
	if strings.Contains(stdout.String(), "secret-token") {
		t.Errorf("output leaks the webhook URL:\n%s", stdout.String())
	}
}

func TestDestinationsCreate_ReadsTheWebhookURLFromStdin(t *testing.T) {
	// Arrange
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)
	f.IOStreams.In = strings.NewReader("https://hooks.slack.com/services/T/B/x\n")

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "create", "ops",
		"--project", "p-1", "--channel", "slack", "--webhook-url-file", "-")

	// Assert
	if err != nil || fake.created.WebhookUrl != "https://hooks.slack.com/services/T/B/x" {
		t.Fatalf("err=%v created=%v", err, fake.created)
	}
}

func TestDestinationsCreate_RejectsAnUnknownChannelAndSeverityBeforeCallingTheServer(t *testing.T) {
	cases := map[string][]string{
		"channel":  {"--channel", "teams", "--min-severity", "info"},
		"severity": {"--channel", "slack", "--min-severity", "fatal"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeDestinationServer{}
			f, stdout := newTestFactory(t, fake)
			f.IOStreams.In = strings.NewReader("https://hooks.slack.com/services/T/B/x")
			args := append([]string{"notifications", "destinations", "create", "x", "--project", "p-1", "--webhook-url-file", "-"}, extra...)

			// Act
			err := execNotificationCommand(t, f, stdout, args...)

			// Assert
			if err == nil || fake.created != nil {
				t.Errorf("err=%v created=%v, want a client-side error", err, fake.created)
			}
		})
	}
}

func TestDestinationsList_ShowsHostFingerprintAndWhyADestinationIsDisabled(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeDestinationServer{})

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "list", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, want := range []string{"ops", "slack", "hooks.slack.com", "ab12", "error", "5 consecutive failures"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestDestinationsUpdate_SendsOnlyTheFlagsGiven(t *testing.T) {
	// Arrange
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "update", "ops",
		"--project", "p-1", "--enable")

	// Assert
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	u := fake.updated
	if u.DestinationId != "dest-1" || !u.GetResource().GetEnabled() || u.GetResource().GetEtag() != "d1" {
		t.Errorf("request = %v", u)
	}
	if paths := u.GetUpdateMask().GetPaths(); !slices.Equal(paths, []string{"enabled"}) {
		t.Errorf("update_mask = %v, want only enabled", paths)
	}
}

func TestDestinationsUpdate_EmptyPrefixListClearsTheFilter(t *testing.T) {
	// Arrange
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "update", "ops",
		"--project", "p-1", "--clear-event-type-prefixes")

	// Assert
	if err != nil || !slices.Contains(fake.updated.GetUpdateMask().GetPaths(), "event_type_prefixes") || len(fake.updated.GetResource().GetEventTypePrefixes()) != 0 {
		t.Fatalf("err=%v updated=%v", err, fake.updated)
	}
}

func TestDestinationsUpdate_FailsWhenNothingIsGiven(t *testing.T) {
	// Arrange
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "update", "ops", "--project", "p-1")

	// Assert
	if err == nil || fake.updated != nil {
		t.Errorf("err=%v updated=%v, want an error without an RPC", err, fake.updated)
	}
}

func TestDestinationsDelete_RequiresConfirmationOffATerminal(t *testing.T) {
	// Arrange
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "delete", "ops", "--project", "p-1")

	// Assert
	if err == nil || fake.deleted != nil {
		t.Errorf("err=%v deleted=%v, want confirmation required", err, fake.deleted)
	}
}

func TestDestinationsDelete_WithYesDeletesByName(t *testing.T) {
	// Arrange
	fake := &fakeDestinationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "delete", "ops", "--project", "p-1", "--yes")

	// Assert
	if err != nil || fake.deleted.DestinationId != "dest-1" {
		t.Fatalf("err=%v deleted=%v", err, fake.deleted)
	}
}

func TestDestinationsTest_ReportsDeliveryAndFailsWhenNotDelivered(t *testing.T) {
	cases := map[string]struct {
		resp    *notificationv1.TestDestinationResponse
		wantErr bool
		want    string
	}{
		"delivered": {&notificationv1.TestDestinationResponse{Delivered: true, HttpStatus: 204}, false, "204"},
		"rejected":  {&notificationv1.TestDestinationResponse{HttpStatus: 404, Error: "destination answered 404"}, true, "destination answered 404"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f, stdout := newTestFactory(t, &fakeDestinationServer{test: tc.resp})

			// Act
			err := execNotificationCommand(t, f, stdout, "notifications", "destinations", "test", "ops", "--project", "p-1")

			// Assert
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got := stdout.String(); !strings.Contains(got, tc.want) && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("neither output %q nor error %v mention %q", got, err, tc.want)
			}
		})
	}
}
