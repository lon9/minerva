// Command loadtest-seed/createproject prepares for k6 E2E load-testing of
// services/project's CreateProject RPC through the full Traefik ForwardAuth
// chain (the loadtest-create-project-e2e record (git history), Phase D of the
// 2026-09-26 perf plan). Unlike phases A-C which test single RPCs in isolation,
// Phase D chains Organization.CheckMembership → Project.Create → IAM.GrantOwner
// → Notification-worker's CoreServiceEnabler.
//
// This seed program:
// 1. Creates a ServiceAccount in IAM's Hydra instance (or reuses an existing one)
// 2. Inserts the SA as a member of the platform Organization (org_id=00000000-0000-0000-0000-000000000001)
// 3. Mints a minerva-gateway-audience bearer token using Client Credentials
// 4. Writes the token to disk so k6 can read it
//
// The k6 script then issues CreateProject RPCs through Traefik (port 8000) using
// this token, which populates X-Minerva-Principal-* headers via ForwardAuth,
// allowing CreateProject's (services/project/connect_server.go) caller
// authentication to succeed.
//
// Usage:
//
//	go run ./scripts/loadtest-seed/createproject \
//	  [-hydra-admin-url=http://localhost:4445] \
//	  [-hydra-public-url=http://localhost:4444] \
//	  [-iam-admin-db-url=postgres://iam:iam@localhost:5432/iam?sslmode=disable] \
//	  [-org-admin-db-url=postgres://organization:organization@localhost:5432/organization?sslmode=disable] \
//	  [-sa-name=loadtest-create-project-sa]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const (
	defaultHydraAdminURL  = "http://localhost:4445"
	defaultHydraPublicURL = "http://localhost:4444"
	defaultIAMAdminDBURL  = "postgres://iam:iam@localhost:5432/iam?sslmode=disable"
	defaultOrgAdminDBURL  = "postgres://organization:organization@localhost:5432/organization?sslmode=disable"
	defaultSAName         = "loadtest-create-project-sa"
	gatewayAudience       = "minerva-gateway"
	platformOrgID         = "00000000-0000-0000-0000-000000000001"

	tokenOut = "scripts/loadtest-seed/createproject/token.txt"
)

func main() {
	hydraAdminURL := flag.String("hydra-admin-url", envOrDefault("IAM_ADMIN_HYDRA_ADMIN_URL", defaultHydraAdminURL), "Hydra admin endpoint")
	hydraPublicURL := flag.String("hydra-public-url", envOrDefault("IAM_ADMIN_HYDRA_PUBLIC_URL", defaultHydraPublicURL), "Hydra public endpoint")
	iamAdminDBURL := flag.String("iam-admin-db-url", envOrDefault("IAM_ADMIN_DATABASE_URL", defaultIAMAdminDBURL), "IAM admin Postgres URL")
	orgAdminDBURL := flag.String("org-admin-db-url", envOrDefault("ORGANIZATION_ADMIN_DATABASE_URL", defaultOrgAdminDBURL), "Organization admin Postgres URL")
	saName := flag.String("sa-name", defaultSAName, "ServiceAccount name to create or reuse")
	flag.Parse()

	if err := run(context.Background(), *hydraAdminURL, *hydraPublicURL, *iamAdminDBURL, *orgAdminDBURL, *saName); err != nil {
		fmt.Fprintf(os.Stderr, "loadtest-seed/createproject: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, hydraAdminURL, hydraPublicURL, iamAdminDBURL, orgAdminDBURL, saName string) error {
	// Create ServiceAccount in Hydra
	hydraClient := hydralogin.HydraClient{AdminURL: hydraAdminURL}
	clientID, clientSecret, err := hydraClient.CreateClient(ctx, "", saName)
	if err != nil {
		return fmt.Errorf("hydra CreateClient: %w", err)
	}
	log.Printf("ServiceAccount client created: client_id=%s", clientID)

	// Create the ServiceAccount in IAM's Postgres
	// The token hook will use this to resolve the principal_id from the Hydra client_id
	// during Client Credentials token generation
	iamDB, err := pgx.Connect(ctx, iamAdminDBURL)
	if err != nil {
		return fmt.Errorf("open iam admin db: %w", err)
	}
	defer iamDB.Close(ctx)

	// service_accounts table: id (UUID), project_id, name, created_at; the
	// Hydra client id lives in hydra_client_credentials_bindings (ADR-0063
	// Decision 4), inserted in the same statement.
	// We use the internal project (00000000-0000-0000-0000-000000000000) for seeding
	internalProjectID := "00000000-0000-0000-0000-000000000000"
	var principalID string
	err = iamDB.QueryRow(ctx,
		`WITH sa AS (
		   INSERT INTO service_accounts (project_id, name)
		   VALUES ($1, $2)
		   RETURNING id
		 ), binding AS (
		   INSERT INTO hydra_client_credentials_bindings (service_account_id, hydra_client_id)
		   SELECT id, $3::text FROM sa
		 )
		 SELECT id FROM sa`,
		internalProjectID, saName, clientID,
	).Scan(&principalID)
	if err != nil {
		return fmt.Errorf("insert service_account: %w", err)
	}
	log.Printf("ServiceAccount in IAM: id=%s, hydra_client_id=%s", principalID, clientID)

	// Insert organization membership in organization's Postgres
	orgDB, err := pgx.Connect(ctx, orgAdminDBURL)
	if err != nil {
		return fmt.Errorf("open org admin db: %w", err)
	}
	defer orgDB.Close(ctx)

	_, err = orgDB.Exec(ctx,
		`INSERT INTO organization_members (organization_id, principal_id, role)
		 VALUES ($1, $2, $3)
		 ON CONFLICT(organization_id, principal_id) DO NOTHING`,
		platformOrgID, principalID, "member",
	)
	if err != nil {
		return fmt.Errorf("insert organization_member: %w", err)
	}
	log.Printf("Organization membership: org=%s, principal=%s", platformOrgID, principalID)

	// Mint token using Client Credentials
	tokenURL := hydraPublicURL + "/oauth2/token"
	cfg := clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     tokenURL,
		Scopes:       []string{},
		EndpointParams: url.Values{
			"audience": {gatewayAudience},
		},
	}
	token, err := cfg.Token(ctx)
	if err != nil {
		return fmt.Errorf("mint token: %w", err)
	}
	if !token.Valid() {
		return errors.New("token not valid")
	}

	if err := os.WriteFile(tokenOut, []byte(token.AccessToken), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", tokenOut, err)
	}
	log.Printf("wrote bearer token to %s (audience=%s, expires_in=%v)", tokenOut, gatewayAudience, time.Until(token.Expiry).Seconds())

	fmt.Printf(`
Seed complete. Ready for k6 load test:
  - Token: %s
  - Organization: %s (platform)
  - ServiceAccount: %s (principal_id=%s)

Next: k6 run scripts/loadtest-seed/createproject/create_project.k6.js
`, tokenOut, platformOrgID, saName, principalID)
	return nil
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
