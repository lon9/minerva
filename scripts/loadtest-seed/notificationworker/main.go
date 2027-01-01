// Command loadtest-seed/notificationworker mints a valid
// NotificationIngestService bearer token and a ghz-ready set of
// PublishEvents payloads to load-test notification-worker's PublishEvents
// RPC (the loadtest-notification-worker-publishevents record (git history)),
// following the same approach loadtest-seed/auditwriter already established:
// PublishEvents has nothing to seed in Postgres, so the real work is minting
// an ingest bearer token from a Hydra client already registered as a
// trusted system service (services/notification.NewIngestAuthInterceptor,
// ADR-0050 reused) - dev-bootstrap.sh already registers iam-admin's Hydra
// client under service_name "iam", so this reuses those credentials
// (IAM_ADMIN_HYDRA_CLIENT_ID/_SECRET) through pkg/platformevents's own
// Client Credentials token source rather than registering a new trusted
// service just for load testing.
//
// Every event is scope=PRINCIPAL: services/notification/fanout.go's FanOut
// is a no-op for PRINCIPAL/GLOBAL scope, so this isolates
// IngestServer.storeAndFanOut's own storage cost from PROJECT/OPERATOR
// scope's additional IAM resolution cost, which is a separate, heavier
// question this script does not attempt to measure. At the time this
// script's original measurement was taken, storage was one
// notificationrepo.Create call per event in a plain loop with no batching
// layer, unlike audit-writer's group-commit batcher; that N+1 has since been
// fixed by notificationrepo.EventRepository.CreateBatch (the loadtest-notification-worker-publishevents record (git history)'s
// Resolution section), but this script's own approach - generating enough
// distinct event ids to avoid resends - remains correct for measuring
// whichever storage path is current.
//
// It writes two files ghz needs: tokenOut (the "Authorization: Bearer ..."
// header value, for ghz's -m) and eventsOut (a JSON array of distinct
// PublishEventsRequest payloads, for ghz's --data-file, cycled round-robin -
// generate at least as many as the ghz run's -n so every event id is used
// exactly once, avoiding a duplicate-id resend being silently treated as
// EVENT_STATUS_ACCEPTED without a new row, which would undercount real
// throughput the same way a reused audit event ID would.
//
// Usage:
//
//	go run ./scripts/loadtest-seed/notificationworker \
//	  -client-id=$IAM_ADMIN_HYDRA_CLIENT_ID -client-secret=$IAM_ADMIN_HYDRA_CLIENT_SECRET \
//	  [-token-url=...] [-events-per-request=1] [-requests=3000]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	defaultTokenURL = "http://localhost:4444/oauth2/token"

	// defaultEventsPerRequest/defaultRequests default to the "1 event per
	// call" baseline scenario. Pass -events-per-request with a larger N (and
	// a correspondingly smaller -requests, to hold the total event count
	// roughly constant) for the N-events-per-call comparison.
	defaultEventsPerRequest = 1
	defaultRequests         = 3000

	tokenOut  = "scripts/loadtest-seed/notificationworker/token.txt"
	eventsOut = "scripts/loadtest-seed/notificationworker/events.json"
)

func main() {
	tokenURL := flag.String("token-url", envOrDefault("NOTIFICATION_WORKER_LOADTEST_HYDRA_TOKEN_URL", defaultTokenURL), "Hydra client_credentials token endpoint")
	clientID := flag.String("client-id", os.Getenv("IAM_ADMIN_HYDRA_CLIENT_ID"), "Hydra client id of a service already registered as a trusted system service")
	clientSecret := flag.String("client-secret", os.Getenv("IAM_ADMIN_HYDRA_CLIENT_SECRET"), "matching client secret")
	eventsPerRequest := flag.Int("events-per-request", defaultEventsPerRequest, "events packed into each PublishEventsRequest")
	requests := flag.Int("requests", defaultRequests, "number of distinct request payloads to generate - pass the same number as ghz's -n so every event id is used exactly once")
	flag.Parse()

	if err := run(context.Background(), *tokenURL, *clientID, *clientSecret, *eventsPerRequest, *requests); err != nil {
		fmt.Fprintf(os.Stderr, "loadtest-seed/notificationworker: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, tokenURL, clientID, clientSecret string, eventsPerRequest, requestCount int) error {
	if clientID == "" || clientSecret == "" {
		return errors.New("client-id and client-secret are required (or set IAM_ADMIN_HYDRA_CLIENT_ID/IAM_ADMIN_HYDRA_CLIENT_SECRET, as dev-bootstrap.sh already writes them into .env)")
	}
	if eventsPerRequest <= 0 || requestCount <= 0 {
		return errors.New("events-per-request and requests must be positive")
	}

	auth, err := fetchIngestAuthorization(ctx, tokenURL, clientID, clientSecret)
	if err != nil {
		return fmt.Errorf("obtain ingest token: %w", err)
	}
	if err := os.WriteFile(tokenOut, []byte(auth), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", tokenOut, err)
	}
	fmt.Printf("wrote ingest bearer token to %s (audience=%s)\n", tokenOut, platformevents.IngestAudience)

	payloads := make([]publishEventsRequest, requestCount)
	for i := range payloads {
		payloads[i] = newPublishEventsRequest(eventsPerRequest)
	}
	data, err := json.Marshal(payloads)
	if err != nil {
		return fmt.Errorf("marshal payloads: %w", err)
	}
	if err := os.WriteFile(eventsOut, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", eventsOut, err)
	}
	fmt.Printf("wrote %d distinct PublishEventsRequest payloads (%d events each, %d events total) to %s\n",
		requestCount, eventsPerRequest, requestCount*eventsPerRequest, eventsOut)
	return nil
}

// fetchIngestAuthorization obtains an ingest-audience bearer token through
// pkg/platformevents's own Client Credentials token source (the same one
// every production sender uses), so this script exercises the real path
// rather than a hand-rolled OAuth2 client.
func fetchIngestAuthorization(ctx context.Context, tokenURL, clientID, clientSecret string) (string, error) {
	md, err := platformevents.NewIngestCredentials(ctx, tokenURL, clientID, clientSecret).GetRequestMetadata(ctx)
	if err != nil {
		return "", err
	}
	auth, ok := md["authorization"]
	if !ok {
		return "", errors.New("token source returned no authorization metadata")
	}
	return auth, nil
}

// notificationEvent mirrors NotificationEvent's JSON shape (notification.proto)
// using the proto field's own snake_case names - protojson's unmarshaler
// accepts either the original field name or its lowerCamelCase JSON name,
// and ghz --data-file substitutes each array element wholesale as the
// request message, so this only needs to be valid protojson input.
type notificationEvent struct {
	ID          string `json:"notification_event_id"`
	EventType   string `json:"event_type"`
	Scope       string `json:"scope"`
	PrincipalID string `json:"principal_id"`
	OccurredAt  string `json:"occur_time"`
	Severity    string `json:"severity"`
}

type publishEventsRequest struct {
	Events []notificationEvent `json:"events"`
}

// newPublishEventsRequest builds one request of n scope=PRINCIPAL events,
// each with its own ULID (services/notification/validate.go's isULID
// requires the canonical 26-char Crockford form, which ulid.Make().String()
// already produces). PRINCIPAL scope keeps services/notification/fanout.go's
// FanOut a no-op, isolating IngestServer.store's own per-event Create cost
// from PROJECT/OPERATOR scope's additional IAM resolution cost. principal_id
// is the event's own ULID: notification-worker never validates that it names
// a real principal (design doc 3.3節's validateEvent only checks the field
// is non-empty for scope=PRINCIPAL), so a fresh, unique value per event is
// sufficient and avoids any single principal_id becoming a hot key.
func newPublishEventsRequest(n int) publishEventsRequest {
	now := time.Now().UTC().Format(time.RFC3339)
	events := make([]notificationEvent, n)
	for i := range events {
		events[i] = notificationEvent{
			ID:          ulid.Make().String(),
			EventType:   "loadtest.publish",
			Scope:       "SCOPE_PRINCIPAL",
			PrincipalID: ulid.Make().String(),
			OccurredAt:  now,
			Severity:    "SEVERITY_INFO",
		}
	}
	return publishEventsRequest{Events: events}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
