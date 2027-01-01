package notification

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

const markerURL = "https://hooks.slack.com/services/T0/B0/SECRETMARKER9999"

type fakeDestinationStore struct {
	mu   sync.Mutex
	rows map[string]notificationrepo.Destination
}

func newFakeDestinationStore() *fakeDestinationStore {
	return &fakeDestinationStore{rows: map[string]notificationrepo.Destination{}}
}

func (f *fakeDestinationStore) Create(_ context.Context, d notificationrepo.Destination) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.Scope == d.Scope && r.Name == d.Name && deref(r.ProjectID) == deref(d.ProjectID) {
			return notificationrepo.ErrDestinationNameTaken
		}
	}
	f.rows[d.ID] = d
	return nil
}
func (f *fakeDestinationStore) Get(_ context.Context, id string) (notificationrepo.Destination, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.rows[id]
	if !ok {
		return notificationrepo.Destination{}, notificationrepo.ErrDestinationNotFound
	}
	return d, nil
}
func (f *fakeDestinationStore) ListByProject(_ context.Context, p string) ([]notificationrepo.Destination, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []notificationrepo.Destination
	for _, d := range f.rows {
		if d.Scope == "PROJECT" && deref(d.ProjectID) == p {
			out = append(out, d)
		}
	}
	return out, nil
}
func (f *fakeDestinationStore) ListPlatform(context.Context) ([]notificationrepo.Destination, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []notificationrepo.Destination
	for _, d := range f.rows {
		if d.Scope == "PLATFORM" {
			out = append(out, d)
		}
	}
	return out, nil
}
func (f *fakeDestinationStore) Update(_ context.Context, d, expected notificationrepo.Destination) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	current, ok := f.rows[d.ID]
	if !ok {
		return notificationrepo.ErrDestinationNotFound
	}
	if destinationETag(current) != destinationETag(expected) {
		return etag.ErrMismatch
	}
	f.rows[d.ID] = d
	return nil
}
func (f *fakeDestinationStore) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rows[id]; !ok {
		return notificationrepo.ErrDestinationNotFound
	}
	delete(f.rows, id)
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type fakeWebhookSender struct {
	gotURL, gotChannel, gotText string
	result                      SendResult
}

func (f *fakeWebhookSender) Send(_ context.Context, channel, url, text string) SendResult {
	f.gotURL, f.gotChannel, f.gotText = url, channel, text
	return f.result
}

func newTestDestinationService(t *testing.T) (*DestinationService, *fakeDestinationStore, *fakeWebhookSender, *bytes.Buffer) {
	t.Helper()
	keys, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	store := newFakeDestinationStore()
	sender := &fakeWebhookSender{result: SendResult{HTTPStatus: 204, Delivered: true}}
	logs := &bytes.Buffer{}
	svc := NewDestinationService(store, keys, sender, slog.New(slog.NewTextHandler(logs, nil)))
	return svc, store, sender, logs
}

func projectTarget(id string) destinationTarget {
	return destinationTarget{Scope: "PROJECT", ProjectID: id}
}

func slackInput(name string) CreateDestinationInput {
	return CreateDestinationInput{Channel: channelSlack, Name: name, WebhookURL: markerURL}
}

func TestDestinationService_CreateSealsTheURLAndExposesOnlyHostAndFingerprint(t *testing.T) {
	// Arrange
	svc, store, _, _ := newTestDestinationService(t)

	// Act
	d, err := svc.Create(context.Background(), projectTarget("p1"), slackInput("ops"), "user-1")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if d.WebhookHost != "hooks.slack.com" || d.WebhookFingerprint != "…9999" || !d.Enabled || d.MinSeverity != "INFO" {
		t.Errorf("destination = %+v", d)
	}
	stored := store.rows[d.ID]
	if bytes.Contains(stored.Sealed.Ciphertext, []byte("SECRETMARKER")) {
		t.Error("the URL is stored in the clear")
	}
	if stored.Sealed.KeyID != "k1" || stored.CreatedBy != "user-1" {
		t.Errorf("stored = %+v", stored)
	}
}

func TestDestinationService_RejectedURLNeverAppearsInTheErrorOrLogs(t *testing.T) {
	// Arrange
	svc, _, _, logs := newTestDestinationService(t)
	bad := "https://evil.example.com/services/SECRETMARKER9999"

	// Act
	_, err := svc.Create(context.Background(), projectTarget("p1"), CreateDestinationInput{Channel: channelSlack, Name: "x", WebhookURL: bad}, "u")

	// Assert
	if !errors.Is(err, ErrInvalidDestination) {
		t.Fatalf("err = %v, want ErrInvalidDestination", err)
	}
	if strings.Contains(err.Error(), "SECRETMARKER") || strings.Contains(logs.String(), "SECRETMARKER") {
		t.Errorf("URL leaked: err=%q logs=%q", err, logs.String())
	}
}

func TestDestinationService_AnotherProjectsDestinationIsNotFound(t *testing.T) {
	// Arrange
	svc, _, _, _ := newTestDestinationService(t)
	d, err := svc.Create(context.Background(), projectTarget("p1"), slackInput("ops"), "u")
	if err != nil {
		t.Fatal(err)
	}
	other := projectTarget("p2")
	newName := "x"

	// Act
	_, getErr := svc.Get(context.Background(), other, d.ID)
	_, updErr := svc.Update(context.Background(), other, d.ID, UpdateDestinationInput{Name: &newName})
	delErr := svc.Delete(context.Background(), other, d.ID)
	_, testErr := svc.Test(context.Background(), other, d.ID)
	_, platformGet := svc.Get(context.Background(), destinationTarget{Scope: "PLATFORM"}, d.ID)

	// Assert
	for name, e := range map[string]error{"get": getErr, "update": updErr, "delete": delErr, "test": testErr, "platform get": platformGet} {
		if !errors.Is(e, ErrDestinationNotFound) {
			t.Errorf("%s across scopes = %v, want ErrDestinationNotFound", name, e)
		}
	}
	if _, err := svc.Get(context.Background(), projectTarget("p1"), d.ID); err != nil {
		t.Errorf("owner get = %v", err)
	}
}

func TestDestinationService_UpdateReplacesTheURLAndReEnablesAnAutoDisabledDestination(t *testing.T) {
	// Arrange
	svc, store, _, _ := newTestDestinationService(t)
	d, _ := svc.Create(context.Background(), projectTarget("p1"), slackInput("ops"), "u")
	row := store.rows[d.ID]
	row.Enabled, row.DisabledReason, row.ConsecutiveFailures = false, "too many failures", 9
	store.rows[d.ID] = row
	newURL := "https://hooks.slack.com/services/T9/B9/NEWTOKEN1234"
	enabled := true

	// Act
	got, err := svc.Update(context.Background(), projectTarget("p1"), d.ID, UpdateDestinationInput{ETag: destinationETag(row), WebhookURL: &newURL, Enabled: &enabled})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.DisabledReason != "" || got.WebhookFingerprint != "…1234" {
		t.Errorf("updated = %+v", got)
	}
	if store.rows[d.ID].ConsecutiveFailures != 0 {
		t.Error("re-enabling must reset the failure count")
	}
}

func TestDestinationService_UpdateRejectsAURLOfTheWrongChannel(t *testing.T) {
	// Arrange
	svc, _, _, _ := newTestDestinationService(t)
	d, _ := svc.Create(context.Background(), projectTarget("p1"), slackInput("ops"), "u")
	discord := "https://discord.com/api/webhooks/1/abcd"

	// Act
	_, err := svc.Update(context.Background(), projectTarget("p1"), d.ID, UpdateDestinationInput{ETag: destinationETag(d), WebhookURL: &discord})

	// Assert
	if !errors.Is(err, ErrInvalidDestination) {
		t.Errorf("err = %v, want ErrInvalidDestination", err)
	}
}

func TestDestinationService_CreateValidatesNameAndSeverityAndDuplicates(t *testing.T) {
	svc, _, _, _ := newTestDestinationService(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, projectTarget("p1"), CreateDestinationInput{Channel: channelSlack, WebhookURL: markerURL}, "u"); !errors.Is(err, ErrInvalidDestination) {
		t.Errorf("empty name = %v", err)
	}
	if _, err := svc.Create(ctx, projectTarget("p1"), slackInput("ops"), "u"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, projectTarget("p1"), slackInput("ops"), "u"); !errors.Is(err, ErrDestinationNameTaken) {
		t.Errorf("duplicate = %v", err)
	}
	if _, err := svc.Create(ctx, projectTarget("p2"), slackInput("ops"), "u"); err != nil {
		t.Errorf("same name in another project = %v", err)
	}
}

func TestDestinationService_TestSendsAThrowawayBodyToTheOpenedURLAndReportsOnlyTheStatus(t *testing.T) {
	// Arrange
	svc, _, sender, logs := newTestDestinationService(t)
	d, _ := svc.Create(context.Background(), projectTarget("p1"), slackInput("ops"), "u")
	sender.result = SendResult{HTTPStatus: 404, Error: "destination returned HTTP 404"}

	// Act
	res, err := svc.Test(context.Background(), projectTarget("p1"), d.ID)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if sender.gotURL != markerURL || sender.gotChannel != channelSlack || sender.gotText == "" {
		t.Errorf("sender got url=%q channel=%q text=%q", sender.gotURL, sender.gotChannel, sender.gotText)
	}
	if res.Delivered || res.HTTPStatus != 404 || strings.Contains(res.Error, "SECRETMARKER") {
		t.Errorf("result = %+v", res)
	}
	if strings.Contains(logs.String(), "SECRETMARKER") {
		t.Errorf("logs leak the URL: %s", logs.String())
	}
}

func TestDestinationService_ListIsScopedToTheTarget(t *testing.T) {
	svc, _, _, _ := newTestDestinationService(t)
	ctx := context.Background()
	_, _ = svc.Create(ctx, projectTarget("p1"), slackInput("a"), "u")
	_, _ = svc.Create(ctx, projectTarget("p2"), slackInput("b"), "u")
	_, _ = svc.Create(ctx, destinationTarget{Scope: "PLATFORM"}, slackInput("c"), "op")

	p1, _ := svc.List(ctx, projectTarget("p1"))
	pl, _ := svc.List(ctx, destinationTarget{Scope: "PLATFORM"})

	if len(p1) != 1 || p1[0].Name != "a" || len(pl) != 1 || pl[0].Name != "c" {
		t.Errorf("p1=%+v platform=%+v", p1, pl)
	}
}

func TestDestinationService_UpdateRefusesAMissingOrStaleEtag(t *testing.T) {
	d := notificationrepo.Destination{ID: "d1", Scope: scopeProject, ProjectID: new("p1"), Name: "ops", Enabled: true}
	store := &fakeDestinationStore{rows: map[string]notificationrepo.Destination{"d1": d}}
	keys, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewDestinationService(store, keys, &fakeWebhookSender{}, slog.New(slog.DiscardHandler))
	name := "renamed"
	disabled := d
	disabled.Enabled = false

	for tag, want := range map[string]error{"": etag.ErrRequired, destinationETag(disabled): etag.ErrMismatch} {
		_, err = svc.Update(context.Background(), projectTarget("p1"), "d1", UpdateDestinationInput{ETag: tag, Name: &name})

		if !errors.Is(err, want) {
			t.Errorf("etag %q: err = %v, want %v", tag, err, want)
		}
	}
	if store.rows["d1"].Name != "ops" {
		t.Errorf("name = %q, want it unchanged", store.rows["d1"].Name)
	}
}
