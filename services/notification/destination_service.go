package notification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

const (
	scopePlatform = "PLATFORM"
	scopeProject  = "PROJECT"

	maxDestinationNameLength = 100
	maxEventTypePrefixes     = 20
	maxPrefixLength          = 128
	destinationAADPurpose    = "notification-destination"
)

var (
	// ErrInvalidDestination reports input that cannot become a destination. Its
	// message never contains the webhook URL (ADR-0135 Decision 4).
	ErrInvalidDestination = errors.New("notification: invalid destination")
	// ErrDestinationNotFound is returned for an unknown id and equally for an id that
	// belongs to another Project or scope, so ids cannot be probed.
	ErrDestinationNotFound = errors.New("notification: destination not found")
	// ErrDestinationNameTaken reports a name already used in the same scope.
	ErrDestinationNameTaken = errors.New("notification: destination name already in use")
)

// DestinationStore is the storage DestinationService needs.
// *notificationrepo.DestinationRepository satisfies it.
type DestinationStore interface {
	Create(ctx context.Context, d notificationrepo.Destination) error
	Get(ctx context.Context, id string) (notificationrepo.Destination, error)
	ListByProject(ctx context.Context, projectID string) ([]notificationrepo.Destination, error)
	ListPlatform(ctx context.Context) ([]notificationrepo.Destination, error)
	Update(ctx context.Context, d, expected notificationrepo.Destination) error
	Delete(ctx context.Context, id string) error
}

// SecretKeys seals and opens webhook URLs. *secretbox.Keyring satisfies it.
type SecretKeys interface {
	Seal(plaintext, aad []byte) (secretbox.Sealed, error)
	Open(s secretbox.Sealed, aad []byte) ([]byte, error)
}

// SendResult is the outcome of one webhook call. Error never contains the URL
// or the receiver's response body.
type SendResult struct {
	HTTPStatus int
	Delivered  bool
	Error      string
	// RetryAfter is the receiver's Retry-After on a 429; zero when absent.
	RetryAfter time.Duration
}

// WebhookSender posts one text message to a destination's webhook.
type WebhookSender interface {
	Send(ctx context.Context, channel, webhookURL, text string) SendResult
}

// destinationTarget is the scope an operation acts in. Every operation that
// takes an id checks the row against it first (ADR-0135 Decision 3).
type destinationTarget struct {
	Scope     string // PLATFORM or PROJECT
	ProjectID string // PROJECT only
}

// CreateDestinationInput is the validated-on-use input of Create.
type CreateDestinationInput struct {
	Channel           string
	Name              string
	WebhookURL        string
	EventTypePrefixes []string
	MinSeverity       string // empty means INFO
}

// UpdateDestinationInput carries the fields to change; nil leaves one alone.
type UpdateDestinationInput struct {
	// ETag is the etag the caller read; see destinationETag.
	ETag              string
	Name              *string
	WebhookURL        *string
	EventTypePrefixes *[]string
	MinSeverity       *string
	Enabled           *bool
}

// DestinationService holds the business rules for notification destinations,
// shared by the tenant and the platform servers.
type DestinationService struct {
	store  DestinationStore
	keys   SecretKeys
	sender WebhookSender
	logger *slog.Logger
}

// NewDestinationService wires the service. All collaborators are required.
func NewDestinationService(store DestinationStore, keys SecretKeys, sender WebhookSender, logger *slog.Logger) *DestinationService {
	if store == nil || keys == nil || sender == nil {
		panic("notification: NewDestinationService requires a store, keys and a sender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &DestinationService{store: store, keys: keys, sender: sender, logger: logger}
}

func aadFor(id string) []byte { return secretbox.AAD(destinationAADPurpose, id) }

// Create validates in, seals the URL and stores a new, enabled destination.
func (s *DestinationService) Create(ctx context.Context, t destinationTarget, in CreateDestinationInput, createdBy string) (notificationrepo.Destination, error) {
	if err := validateName(in.Name); err != nil {
		return notificationrepo.Destination{}, err
	}
	if err := validateFilters(in.EventTypePrefixes, in.MinSeverity); err != nil {
		return notificationrepo.Destination{}, err
	}
	hook, err := parseWebhookURL(in.Channel, in.WebhookURL)
	if err != nil {
		return notificationrepo.Destination{}, fmt.Errorf("%w: %s", ErrInvalidDestination, trimPrefix(err))
	}
	id := ulid.Make().String()
	sealed, err := s.keys.Seal([]byte(hook.URL), aadFor(id))
	if err != nil {
		return notificationrepo.Destination{}, fmt.Errorf("notification: seal webhook url: %w", err)
	}
	d := notificationrepo.Destination{
		ID: id, Scope: t.Scope, Channel: in.Channel, Name: in.Name,
		Sealed: sealed, WebhookHost: hook.Host, WebhookFingerprint: hook.Fingerprint,
		EventTypePrefixes: in.EventTypePrefixes, MinSeverity: in.MinSeverity,
		Enabled: true, CreatedBy: createdBy,
	}
	if d.MinSeverity == "" {
		d.MinSeverity = "INFO"
	}
	if t.Scope == scopeProject {
		p := t.ProjectID
		d.ProjectID = &p
	}
	if err := s.store.Create(ctx, d); err != nil {
		return notificationrepo.Destination{}, mapStoreError(err)
	}
	return s.store.Get(ctx, id)
}

// List returns the target's destinations.
func (s *DestinationService) List(ctx context.Context, t destinationTarget) ([]notificationrepo.Destination, error) {
	if t.Scope == scopePlatform {
		return s.store.ListPlatform(ctx)
	}
	return s.store.ListByProject(ctx, t.ProjectID)
}

// Get returns one destination of the target.
func (s *DestinationService) Get(ctx context.Context, t destinationTarget, id string) (notificationrepo.Destination, error) {
	return s.load(ctx, t, id)
}

// Update applies in to a destination of the target. Enabling clears the
// disabled reason and the failure count; a new URL must suit the channel.
func (s *DestinationService) Update(ctx context.Context, t destinationTarget, id string, in UpdateDestinationInput) (notificationrepo.Destination, error) {
	d, err := s.load(ctx, t, id)
	if err != nil {
		return notificationrepo.Destination{}, err
	}
	if err := etag.Check(destinationETag(d), in.ETag); err != nil {
		return notificationrepo.Destination{}, err
	}
	read := d
	if in.Name != nil {
		if err := validateName(*in.Name); err != nil {
			return notificationrepo.Destination{}, err
		}
		d.Name = *in.Name
	}
	if in.EventTypePrefixes != nil || in.MinSeverity != nil {
		prefixes, severity := d.EventTypePrefixes, d.MinSeverity
		if in.EventTypePrefixes != nil {
			prefixes = *in.EventTypePrefixes
		}
		if in.MinSeverity != nil {
			severity = *in.MinSeverity
		}
		if err := validateFilters(prefixes, severity); err != nil {
			return notificationrepo.Destination{}, err
		}
		d.EventTypePrefixes = prefixes
		if severity != "" {
			d.MinSeverity = severity
		}
	}
	if in.WebhookURL != nil {
		hook, err := parseWebhookURL(d.Channel, *in.WebhookURL)
		if err != nil {
			return notificationrepo.Destination{}, fmt.Errorf("%w: %s", ErrInvalidDestination, trimPrefix(err))
		}
		sealed, err := s.keys.Seal([]byte(hook.URL), aadFor(d.ID))
		if err != nil {
			return notificationrepo.Destination{}, fmt.Errorf("notification: seal webhook url: %w", err)
		}
		d.Sealed, d.WebhookHost, d.WebhookFingerprint = sealed, hook.Host, hook.Fingerprint
	}
	if in.Enabled != nil {
		d.Enabled = *in.Enabled
		if *in.Enabled {
			d.DisabledReason, d.ConsecutiveFailures = "", 0
		} else if d.DisabledReason == "" {
			d.DisabledReason = "disabled by a user"
		}
	}
	if err := s.store.Update(ctx, d, read); err != nil {
		return notificationrepo.Destination{}, mapStoreError(err)
	}
	return s.store.Get(ctx, d.ID)
}

// Delete removes a destination of the target.
func (s *DestinationService) Delete(ctx context.Context, t destinationTarget, id string) error {
	if _, err := s.load(ctx, t, id); err != nil {
		return err
	}
	return mapStoreError(s.store.Delete(ctx, id))
}

// Test sends one throwaway message to the destination's webhook. The result is
// the status and a sanitised reason only.
func (s *DestinationService) Test(ctx context.Context, t destinationTarget, id string) (SendResult, error) {
	d, err := s.load(ctx, t, id)
	if err != nil {
		return SendResult{}, err
	}
	plain, err := s.keys.Open(d.Sealed, aadFor(d.ID))
	if err != nil {
		s.logger.ErrorContext(ctx, "notification: open webhook url failed", "destination_id", d.ID, "key_id", d.Sealed.KeyID)
		return SendResult{}, errors.New("notification: cannot open the stored webhook url")
	}
	return s.sender.Send(ctx, d.Channel, string(plain), testMessage(d)), nil
}

// load fetches the destination and checks it belongs to t, reporting any
// mismatch as not found.
func (s *DestinationService) load(ctx context.Context, t destinationTarget, id string) (notificationrepo.Destination, error) {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return notificationrepo.Destination{}, mapStoreError(err)
	}
	if d.Scope != t.Scope || (t.Scope == scopeProject && (d.ProjectID == nil || *d.ProjectID != t.ProjectID)) {
		return notificationrepo.Destination{}, ErrDestinationNotFound
	}
	return d, nil
}

func testMessage(d notificationrepo.Destination) string {
	return fmt.Sprintf("Test notification from minerva for the destination %q. If you can read this, the webhook works.", d.Name)
}

func mapStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, notificationrepo.ErrDestinationNotFound):
		return ErrDestinationNotFound
	case errors.Is(err, notificationrepo.ErrDestinationNameTaken):
		return ErrDestinationNameTaken
	}
	return err
}

// destinationETag covers what UpdateDestination can change. update_time is not
// used: delivery results move it. The nonce stands for the webhook URL, which
// every seal replaces; a destination disabled by failures does change the etag.
func destinationETag(d notificationrepo.Destination) string {
	return etag.FromContent(d.Name, d.Sealed.Nonce, d.EventTypePrefixes, d.MinSeverity, d.Enabled)
}

func trimPrefix(err error) string { return strings.TrimPrefix(err.Error(), "notification: ") }

func validateName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidDestination)
	}
	if len(name) > maxDestinationNameLength {
		return fmt.Errorf("%w: name is longer than %d bytes", ErrInvalidDestination, maxDestinationNameLength)
	}
	return nil
}

func validateFilters(prefixes []string, minSeverity string) error {
	if len(prefixes) > maxEventTypePrefixes {
		return fmt.Errorf("%w: at most %d event type prefixes", ErrInvalidDestination, maxEventTypePrefixes)
	}
	for _, p := range prefixes {
		if p == "" || len(p) > maxPrefixLength {
			return fmt.Errorf("%w: an event type prefix must be 1 to %d bytes", ErrInvalidDestination, maxPrefixLength)
		}
	}
	switch minSeverity {
	case "", "INFO", "WARNING", "ERROR":
		return nil
	}
	return fmt.Errorf("%w: min_severity must be INFO, WARNING or ERROR", ErrInvalidDestination)
}
