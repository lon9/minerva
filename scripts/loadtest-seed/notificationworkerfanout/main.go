// Command loadtest-seed/notificationworkerfanout seeds a synthetic Project's
// IAM RoleBindings directly in Postgres and mints PublishEvents payloads with
// scope=PROJECT, to load-test services/notification/fanout.go's
// RecipientResolver.ResolveProject path - the "PROJECT/OPERATOR scope's
// fan-out cost is unmeasured" follow-up
// (the loadtest-notification-worker-publishevents record (git history)) that
// loadtest-seed/notificationworker deliberately left out by sending only
// scope=PRINCIPAL events.
//
// Unlike a real CreateProject, this never calls Project Service,
// Organization Service, or IamPlatformAdminService.GrantRoleToServiceGroup:
// IAM's RoleBinding/CheckPermission/ListRoleBindings machinery has no notion
// of a Project actually "existing" (services/notification/validate.go's
// project_id check is just a UUID-shape regex), so every row this script
// needs can be inserted straight into IAM's Postgres - the same
// direct-SQL-for-setup, real-RPC-for-the-call-being-measured split
// loadtest-seed/createproject already established for Organization
// membership.
//
// Setup performed directly in IAM's Postgres for every run, for one fresh
// project_id:
//  1. notification-worker's own trusted ServiceAccount (looked up by
//     NOTIFICATION_WORKER_HYDRA_CLIENT_ID) is granted the predefined
//     "iam.security.reviewer" role - the RoleBinding
//     IamPlatformAdminService.GrantRoleToServiceGroup would otherwise
//     create at CreateProject time, needed for this worker's own outbound
//     ListRoleBindings/ListGroupMembers calls to pass requirePermission.
//  2. -recipients candidate principals (fresh random UUIDs, never real
//     users) are each granted the basic "strategos" role. The PublishEvents
//     bearer token below reuses IAM Admin's own trusted-service Hydra
//     credentials (service_name "iam", same as loadtest-seed/
//     notificationworker), so RecipientResolver.ResolveProject checks
//     "iam.notifications.receive" (services/iam/admin/permissions.go),
//     which is tier=Admin - only "strategos" (the basic admin-tier role)
//     carries that bit, unlike "scout"/"tactician".
//
// Usage:
//
//	go run ./scripts/loadtest-seed/notificationworkerfanout \
//	  -client-id=$IAM_ADMIN_HYDRA_CLIENT_ID -client-secret=$IAM_ADMIN_HYDRA_CLIENT_SECRET \
//	  -notification-worker-hydra-client-id=$NOTIFICATION_WORKER_HYDRA_CLIENT_ID \
//	  -recipients=50 [-requests=200]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"

	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	defaultTokenURL   = "http://localhost:4444/oauth2/token"
	defaultIAMDBURL   = "postgres://iam:iam@localhost:5432/iam?sslmode=disable"
	defaultRecipients = 10
	defaultRequests   = 200

	securityReviewerRoleName = "iam.security.reviewer"
	adminTierBasicRoleName   = "strategos"

	tokenOut  = "scripts/loadtest-seed/notificationworkerfanout/token.txt"
	eventsOut = "scripts/loadtest-seed/notificationworkerfanout/events.json"
)

func main() {
	tokenURL := flag.String("token-url", envOrDefault("NOTIFICATION_WORKER_LOADTEST_HYDRA_TOKEN_URL", defaultTokenURL), "Hydra client_credentials token endpoint")
	clientID := flag.String("client-id", os.Getenv("IAM_ADMIN_HYDRA_CLIENT_ID"), "Hydra client id of a service already registered as a trusted system service (mints the PublishEvents token, source_service=\"iam\")")
	clientSecret := flag.String("client-secret", os.Getenv("IAM_ADMIN_HYDRA_CLIENT_SECRET"), "matching client secret")
	notificationWorkerHydraClientID := flag.String("notification-worker-hydra-client-id", os.Getenv("NOTIFICATION_WORKER_HYDRA_CLIENT_ID"), "notification-worker's own Hydra client id, used to look up its service_accounts.id")
	iamDBURL := flag.String("iam-db-url", envOrDefault("IAM_ADMIN_DATABASE_URL", defaultIAMDBURL), "IAM Postgres URL")
	recipients := flag.Int("recipients", defaultRecipients, "candidate principals to grant the notifications.receive permission on the synthetic project")
	requestCount := flag.Int("requests", defaultRequests, "number of distinct PublishEventsRequest payloads to generate - pass the same number as ghz's -n")
	flag.Parse()

	if err := run(context.Background(), *tokenURL, *clientID, *clientSecret, *notificationWorkerHydraClientID, *iamDBURL, *recipients, *requestCount); err != nil {
		fmt.Fprintf(os.Stderr, "loadtest-seed/notificationworkerfanout: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, tokenURL, clientID, clientSecret, notificationWorkerHydraClientID, iamDBURL string, recipients, requestCount int) error {
	if clientID == "" || clientSecret == "" {
		return errors.New("client-id and client-secret are required (or set IAM_ADMIN_HYDRA_CLIENT_ID/IAM_ADMIN_HYDRA_CLIENT_SECRET)")
	}
	if notificationWorkerHydraClientID == "" {
		return errors.New("notification-worker-hydra-client-id is required (or set NOTIFICATION_WORKER_HYDRA_CLIENT_ID, as dev-bootstrap.sh already writes it into .env)")
	}
	if recipients <= 0 || requestCount <= 0 {
		return errors.New("recipients and requests must be positive")
	}

	projectID, err := seedProjectRoleBindings(ctx, iamDBURL, notificationWorkerHydraClientID, recipients)
	if err != nil {
		return fmt.Errorf("seed IAM RoleBindings: %w", err)
	}
	fmt.Printf("seeded project_id=%s with %d recipient(s) holding %q\n", projectID, recipients, adminTierBasicRoleName)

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
		payloads[i] = newPublishEventsRequest(projectID)
	}
	data, err := json.Marshal(payloads)
	if err != nil {
		return fmt.Errorf("marshal payloads: %w", err)
	}
	if err := os.WriteFile(eventsOut, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", eventsOut, err)
	}
	fmt.Printf("wrote %d distinct PublishEventsRequest payloads (1 SCOPE_PROJECT event each) to %s\n", requestCount, eventsOut)
	return nil
}

// seedProjectRoleBindings opens iamDBURL directly and inserts the
// RoleBindings a real CreateProject + N GrantRole calls would otherwise
// produce, for one freshly generated project_id. Returns that project_id.
func seedProjectRoleBindings(ctx context.Context, iamDBURL, notificationWorkerHydraClientID string, recipients int) (string, error) {
	db, err := pgx.Connect(ctx, iamDBURL)
	if err != nil {
		return "", fmt.Errorf("connect: %w", err)
	}
	defer db.Close(ctx)

	var notificationWorkerPrincipalID string
	err = db.QueryRow(ctx, `SELECT service_account_id FROM hydra_client_credentials_bindings WHERE hydra_client_id = $1`, notificationWorkerHydraClientID).Scan(&notificationWorkerPrincipalID)
	if err != nil {
		return "", fmt.Errorf("look up notification-worker's service_account (hydra_client_id=%s): %w", notificationWorkerHydraClientID, err)
	}

	var reviewerRoleID string
	err = db.QueryRow(ctx, `SELECT id FROM roles WHERE type = 'predefined' AND name = $1`, securityReviewerRoleName).Scan(&reviewerRoleID)
	if err != nil {
		return "", fmt.Errorf("look up %q role (has seed-iam-permissions run?): %w", securityReviewerRoleName, err)
	}

	var recipientRoleID string
	err = db.QueryRow(ctx, `SELECT id FROM roles WHERE type = 'basic' AND name = $1`, adminTierBasicRoleName).Scan(&recipientRoleID)
	if err != nil {
		return "", fmt.Errorf("look up %q role: %w", adminTierBasicRoleName, err)
	}

	projectID := uuid.New().String()

	_, err = db.Exec(ctx,
		`INSERT INTO role_bindings (project_id, principal_type, principal_id, role_id) VALUES ($1, 'service_account', $2, $3)`,
		projectID, notificationWorkerPrincipalID, reviewerRoleID,
	)
	if err != nil {
		return "", fmt.Errorf("grant notification-worker %q: %w", securityReviewerRoleName, err)
	}

	recipientIDs := make([]string, recipients)
	for i := range recipientIDs {
		recipientIDs[i] = uuid.New().String()
	}
	batch := &pgx.Batch{}
	for _, id := range recipientIDs {
		batch.Queue(
			`INSERT INTO role_bindings (project_id, principal_type, principal_id, role_id) VALUES ($1, 'user', $2, $3)`,
			projectID, id, recipientRoleID,
		)
	}
	results := db.SendBatch(ctx, batch)
	defer results.Close()
	for range recipientIDs {
		if _, err := results.Exec(); err != nil {
			return "", fmt.Errorf("grant recipient %q: %w", adminTierBasicRoleName, err)
		}
	}
	return projectID, nil
}

// fetchIngestAuthorization mirrors loadtest-seed/notificationworker's
// identically-named helper.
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

type notificationEvent struct {
	ID         string `json:"notification_event_id"`
	EventType  string `json:"event_type"`
	Scope      string `json:"scope"`
	ProjectID  string `json:"project_id"`
	OccurredAt string `json:"occur_time"`
	Severity   string `json:"severity"`
}

type publishEventsRequest struct {
	Events []notificationEvent `json:"events"`
}

// newPublishEventsRequest builds one request of a single scope=PROJECT
// event targeting projectID, with a fresh ULID id so ghz's repeated calls
// never resend the same event (a resend would still be stored as accepted,
// but a stable id makes any accidental resend visible instead of masked).
func newPublishEventsRequest(projectID string) publishEventsRequest {
	return publishEventsRequest{Events: []notificationEvent{{
		ID:         ulid.Make().String(),
		EventType:  "loadtest.fanout",
		Scope:      "SCOPE_PROJECT",
		ProjectID:  projectID,
		OccurredAt: time.Now().UTC().Format(time.RFC3339),
		Severity:   "SEVERITY_INFO",
	}}}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
