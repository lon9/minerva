// Command loadtest-seed/auditwriter mints a valid AuditIngestService bearer
// token and a ghz-ready set of RecordEvents payloads to load-test
// audit-writer's RecordEvents RPC
// (the loadtest-audit-writer-recordevents record (git history)). Unlike
// loadtest-seed/iamauthz, RecordEvents has nothing to seed in Postgres:
// every call instead needs a bearer token from a Hydra client already
// registered as a trusted system service (services/audit.NewIngestAuthInterceptor,
// ADR-0050) - dev-bootstrap.sh already registers iam-admin's Hydra client
// under service_name "iam" for production use, so this reuses those
// credentials rather than registering a new trusted service just for load
// testing.
//
// It writes two files ghz needs: tokenOut (the "Authorization: Bearer ..."
// header value, for ghz's -m) and eventsOut (a JSON array of distinct
// RecordEventsRequest payloads, for ghz's --data-file, cycled round-robin -
// generate at least as many as the ghz run's -n so every event id is used
// exactly once. Reusing one payload across concurrent calls would let the
// batcher's group commit (services/audit/batcher.go's uniqueByID) silently
// dedupe requests that land in the same flush window, undercounting the
// real ClickHouse insert rate without ever showing up as an RPC-level error.
//
// Usage:
//
//	go run ./scripts/loadtest-seed/auditwriter \
//	  -client-id=$IAM_ADMIN_HYDRA_CLIENT_ID -client-secret=$IAM_ADMIN_HYDRA_CLIENT_SECRET \
//	  [-token-url=...] [-source-service=iam] [-project-id=...] \
//	  [-events-per-request=1000] [-requests=200]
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

	"github.com/lon9/minerva/pkg/auditlog"
)

const (
	defaultTokenURL      = "http://localhost:4444/oauth2/token"
	defaultSourceService = "iam"

	// defaultProjectID is audit-writer's own default
	// AUDIT_WRITER_INTERNAL_PROJECT_ID (cmd/audit-writer/config.go), reused
	// here so no retention policy row needs seeding: the resolver's Postgres
	// miss for any other project_id falls back to the default retention
	// class anyway (main.go's "an unreachable Postgres must not stop the
	// writer" comment), but reusing this one avoids even that lookup racing
	// with the throughput measurement.
	defaultProjectID = "00000000-0000-0000-0000-000000000000"

	// defaultEventsPerRequest/defaultRequests are sized off audit-log-design.md
	// 6章's own benchmark note (100 events/insert cannot reach 10k events/s,
	// 1,000+ can): 200 requests x 1,000 events each is 200,000 events, enough
	// for ghz to sustain a multi-second run at a five-figure events/s rate
	// without ever repeating a payload.
	defaultEventsPerRequest = 1000
	defaultRequests         = 200

	tokenOut  = "scripts/loadtest-seed/auditwriter/token.txt"
	eventsOut = "scripts/loadtest-seed/auditwriter/events.json"
)

func main() {
	tokenURL := flag.String("token-url", envOrDefault("AUDIT_WRITER_LOADTEST_HYDRA_TOKEN_URL", defaultTokenURL), "Hydra client_credentials token endpoint")
	clientID := flag.String("client-id", os.Getenv("IAM_ADMIN_HYDRA_CLIENT_ID"), "Hydra client id of a service already registered as a trusted system service")
	clientSecret := flag.String("client-secret", os.Getenv("IAM_ADMIN_HYDRA_CLIENT_SECRET"), "matching client secret")
	sourceService := flag.String("source-service", defaultSourceService, "the trusted service's registered service_name - must match the Hydra client's identity exactly, or the writer refuses the request (source_mismatch)")
	projectID := flag.String("project-id", defaultProjectID, "project_id every seeded event carries")
	eventsPerRequest := flag.Int("events-per-request", defaultEventsPerRequest, "events packed into each RecordEventsRequest")
	requests := flag.Int("requests", defaultRequests, "number of distinct request payloads to generate - pass the same number as ghz's -n so every event id is used exactly once")
	flag.Parse()

	if err := run(context.Background(), *tokenURL, *clientID, *clientSecret, *sourceService, *projectID, *eventsPerRequest, *requests); err != nil {
		fmt.Fprintf(os.Stderr, "loadtest-seed/auditwriter: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, tokenURL, clientID, clientSecret, sourceService, projectID string, eventsPerRequest, requestCount int) error {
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
	fmt.Printf("wrote ingest bearer token to %s (audience=%s)\n", tokenOut, auditlog.IngestAudience)

	payloads := make([]recordEventsRequest, requestCount)
	for i := range payloads {
		payloads[i] = newRecordEventsRequest(sourceService, projectID, eventsPerRequest)
	}
	data, err := json.Marshal(payloads)
	if err != nil {
		return fmt.Errorf("marshal payloads: %w", err)
	}
	if err := os.WriteFile(eventsOut, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", eventsOut, err)
	}
	fmt.Printf("wrote %d distinct RecordEventsRequest payloads (%d events each, %d events total) to %s\n",
		requestCount, eventsPerRequest, requestCount*eventsPerRequest, eventsOut)
	return nil
}

// fetchIngestAuthorization obtains an ingest-audience bearer token through
// pkg/auditlog's own Client Credentials token source (the same one every
// production sender uses), so this script is exercising the real path rather
// than a hand-rolled OAuth2 client.
func fetchIngestAuthorization(ctx context.Context, tokenURL, clientID, clientSecret string) (string, error) {
	md, err := auditlog.NewIngestCredentials(ctx, tokenURL, clientID, clientSecret).GetRequestMetadata(ctx)
	if err != nil {
		return "", err
	}
	auth, ok := md["authorization"]
	if !ok {
		return "", errors.New("token source returned no authorization metadata")
	}
	return auth, nil
}

// auditEvent mirrors AuditEvent's JSON shape (audit.proto) using the proto
// field's own snake_case names - protojson's unmarshaler accepts either the
// original field name or its lowerCamelCase JSON name, and ghz --data-file
// substitutes each array element wholesale as the request message, so this
// only needs to be valid protojson input, not canonical protojson output.
type auditEvent struct {
	ID            string `json:"audit_event_id"`
	ProjectID     string `json:"project_id"`
	OccurredAt    string `json:"occur_time"`
	ActorType     string `json:"actor_type"`
	ActorID       string `json:"actor_id"`
	Action        string `json:"action"`
	ResourceType  string `json:"resource_type"`
	ResourceID    string `json:"resource_id"`
	Outcome       string `json:"outcome"`
	SourceService string `json:"source_service"`
}

type recordEventsRequest struct {
	Events []auditEvent `json:"events"`
}

// newRecordEventsRequest builds one request of n events, each with its own
// ULID (services/audit/validate.go's isULID requires the canonical 26-char
// Crockford form, which ulid.Make().String() already produces - the same
// call pkg/auditlog/client.go uses to mint AuditEvent.ID in production).
// occur_time is stamped "now": validateEvent allows up to 7 days in the
// past, comfortably longer than any load-test session, so a payload
// generated once by this script stays valid for the whole run.
func newRecordEventsRequest(sourceService, projectID string, n int) recordEventsRequest {
	now := time.Now().UTC().Format(time.RFC3339)
	events := make([]auditEvent, n)
	for i := range events {
		events[i] = auditEvent{
			ID:            ulid.Make().String(),
			ProjectID:     projectID,
			OccurredAt:    now,
			ActorType:     "ACTOR_TYPE_SERVICE_ACCOUNT",
			ActorID:       sourceService,
			Action:        "loadtest.record",
			ResourceType:  "loadtest",
			ResourceID:    ulid.Make().String(),
			Outcome:       "OUTCOME_SUCCESS",
			SourceService: sourceService,
		}
	}
	return recordEventsRequest{Events: events}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
