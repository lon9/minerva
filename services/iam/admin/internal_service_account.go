package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/db/repo"
)

// projectServiceAccountProvisioner is the subset of *ServiceAccountService
// CreateInternalServiceAccount needs.
type projectServiceAccountProvisioner interface {
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error)
	Create(ctx context.Context, projectID, name string) (repo.ServiceAccount, string, string, error)
}

// CreateInternalServiceAccountResult reports whether a new ServiceAccount
// was created or an existing one was found, and its Hydra client_secret
// when one is available.
type CreateInternalServiceAccountResult struct {
	ServiceAccount repo.ServiceAccount
	// ClientSecret is only set when AlreadyExisted is false: Hydra (and
	// IAM, which never stores it - service_account.go's Create doc comment)
	// returns a client_secret exactly once, at creation.
	ClientSecret   string
	AlreadyExisted bool
}

// CreateInternalServiceAccount idempotently creates, or finds, a
// caller-named ServiceAccount under the fixed internal Project (ADR-0025
// Decision 1, ADR-0026) - e.g. Project Service authenticates to IAM Admin
// as the one created with name="project-service"
// (project-service-design.md 3章). It replaces the previously fully-manual
// deploy step (docs/todo/project-service-implementation-todo.md's
// "手動のデプロイ時ブートストラップ手順として.env.exampleにコメントで記載
// しただけ").
//
// projectID is the ServiceAccount's "home" Project (iam-service-design.md
// 5章's Principal table: ServiceAccount is a Project resource with an
// owner project) - it is stored only as service_accounts.project_id
// metadata with no FK (db/migrations/000005_create_service_accounts.up.sql:
// "projects are owned by the separate Project Service's schema"). It plays
// no role in whether the resulting ServiceAccount is trusted to call
// the trusted-guarded RPCs - that is a separate step, registering the
// returned ServiceAccount's ID into trusted_system_services via
// RegisterTrustedSystemService (ADR-0025).
//
// name must be non-empty; the underlying store's UNIQUE(project_id, name)
// constraint rejects a collision with an unrelated existing name the same
// way Create already does.
//
// Re-running this against the same projectID/name after a successful first
// run finds the existing ServiceAccount by name instead of erroring on that
// UNIQUE constraint - but cannot recover its client_secret (Hydra/IAM only
// ever return it once), so a re-run confirms the ServiceAccount's identity
// for the operator without rotating or re-displaying the secret.
func CreateInternalServiceAccount(ctx context.Context, accounts projectServiceAccountProvisioner, projectID, name string) (CreateInternalServiceAccountResult, error) {
	if name == "" {
		return CreateInternalServiceAccountResult{}, fmt.Errorf("admin: create internal service account: name must not be empty")
	}
	return createOrFindServiceAccountByName(ctx, accounts, projectID, name)
}

// createOrFindServiceAccountByName is CreateInternalServiceAccount's
// "find by name across every page, else create" idempotency logic.
func createOrFindServiceAccountByName(ctx context.Context, accounts projectServiceAccountProvisioner, projectID, name string) (CreateInternalServiceAccountResult, error) {
	// List is paginated in the real store (ServiceAccountService.List
	// clamps to defaultServiceAccountPageSize=50, ordered by id rather than
	// creation time), so a target Project holding more than a page's worth
	// of ServiceAccounts could have the target name sort onto a later
	// page. Walking every page here - rather than checking page 1 alone -
	// is what keeps a re-run idempotent regardless of how many other
	// ServiceAccounts have since been added to the same Project.
	pageToken := ""
	for {
		existing, nextPageToken, err := accounts.List(ctx, projectID, 0, pageToken)
		if err != nil {
			return CreateInternalServiceAccountResult{}, fmt.Errorf("admin: create or find service account: list existing: %w", err)
		}
		for _, account := range existing {
			if account.Name == name {
				return CreateInternalServiceAccountResult{ServiceAccount: account, AlreadyExisted: true}, nil
			}
		}
		if nextPageToken == "" {
			break
		}
		pageToken = nextPageToken
	}

	account, _, clientSecret, err := accounts.Create(ctx, projectID, name)
	if err != nil {
		return CreateInternalServiceAccountResult{}, fmt.Errorf("admin: create or find service account: create: %w", err)
	}
	return CreateInternalServiceAccountResult{ServiceAccount: account, ClientSecret: clientSecret}, nil
}

// rotateServiceAccountSecretProvisioner is the subset of
// *ServiceAccountService RotateServiceAccountSecret needs.
type rotateServiceAccountSecretProvisioner interface {
	RotateKey(ctx context.Context, id string) (clientID, newSecret string, err error)
}

// RotateServiceAccountSecretResult reports the rotated ServiceAccount's
// Hydra client_id and its freshly issued client_secret.
type RotateServiceAccountSecretResult struct {
	HydraClientID string
	ClientSecret  string
}

// RotateServiceAccountSecret is the one-shot recovery path for when the
// client_secret CreateInternalServiceAccount printed at creation time was
// lost before an operator recorded it: re-running CreateInternalServiceAccount
// cannot recover it, since a re-run against an existing ServiceAccount
// returns an empty ClientSecret by design (Hydra/IAM only ever return a
// secret once, at issuance). Rotating instead issues a brand new secret via
// Hydra, invalidating whichever secret the caller currently holds - e.g.
// PROJECT_ADMIN_HYDRA_CLIENT_SECRET must be updated (and project-admin
// restarted) immediately afterward using the value this prints when
// rotating Project Service's own account. Works for any ServiceAccount
// under serviceAccountID, not only Project Service's (ADR-0043 renamed this
// from RotateProjectServiceAccountSecret to reflect that it always was).
func RotateServiceAccountSecret(ctx context.Context, accounts rotateServiceAccountSecretProvisioner, serviceAccountID string) (RotateServiceAccountSecretResult, error) {
	clientID, newSecret, err := accounts.RotateKey(ctx, serviceAccountID)
	if err != nil {
		return RotateServiceAccountSecretResult{}, fmt.Errorf("admin: rotate service account secret: %w", err)
	}
	return RotateServiceAccountSecretResult{HydraClientID: clientID, ClientSecret: newSecret}, nil
}
