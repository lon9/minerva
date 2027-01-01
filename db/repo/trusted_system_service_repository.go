package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// TrustedSystemService is one row of trusted_system_services (ADR-0025
// Decision 2): a ServiceAccount a human Platform Operator has explicitly
// registered as a trusted internal system service, allowed to call the
// trusted-guarded IamPlatformAdminService RPCs without CheckPermission. ServiceName/
// OperatorEndpoint (ADR-0029/0030) are optional: set only for a trusted
// service that also exposes a ServiceOperatorService surface other services
// can reach by name.
type TrustedSystemService struct {
	ServiceAccountID string
	GrantedBy        string
	GrantedAt        time.Time
	ServiceName      *string
	OperatorEndpoint *string
	// ServiceGroup names the service this ServiceAccount belongs to (ADR-0098).
	// Unlike ServiceName it is not unique.
	ServiceGroup *string
	// ReceivesOperatorNotifications is true when OPERATOR-scope notifications
	// are also delivered to this ServiceAccount (ADR-0126). Set only by
	// SetReceivesOperatorNotifications; Register never changes it.
	ReceivesOperatorNotifications bool
}

// TrustedSystemServiceRepository backs the trusted system service registry
// (ADR-0025): the management RPCs (RegisterTrustedSystemService/
// RevokeTrustedSystemService/ListTrustedSystemServices/GetByServiceName) and
// the token hook's status lookup (GetByServiceAccountID, ADR-0049) - fully
// independent of the Tenant RBAC engine (roles/role_bindings/permissions,
// ADR-0017), same as PlatformOperatorRepository.
type TrustedSystemServiceRepository struct {
	db querier
}

func NewTrustedSystemServiceRepository(db querier) *TrustedSystemServiceRepository {
	return &TrustedSystemServiceRepository{db: db}
}

// Register idempotently records serviceAccountID as trusted, granted by
// grantedBy (ADR-0025 Consequences: "granted_by/granted_atで...監査できる"),
// optionally also recording serviceName/operatorEndpoint (ADR-0029/0030) and
// serviceGroup (ADR-0098); an empty string for any of them means "not set"/NULL.
// Re-registering an already-trusted ServiceAccount updates those three but
// keeps the original granted_by/granted_at - same "upsert but keep the
// grant provenance" idempotency convention as before, now extended to the
// those columns via ON CONFLICT DO UPDATE instead of DO NOTHING.
func (r *TrustedSystemServiceRepository) Register(ctx context.Context, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup string) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO trusted_system_services (service_account_id, granted_by, service_name, operator_endpoint, service_group)
		 VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, ''))
		 ON CONFLICT (service_account_id) DO UPDATE
		 SET service_name = NULLIF($3, ''), operator_endpoint = NULLIF($4, ''), service_group = NULLIF($5, '')`,
		serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup,
	)
	if err != nil {
		return fmt.Errorf("repo: register trusted system service: %w", err)
	}
	return nil
}

// SetReceivesOperatorNotifications turns delivery of OPERATOR-scope
// notifications to serviceAccountID on or off (ADR-0126). Idempotent. Returns
// ErrNotFound if serviceAccountID is not registered.
func (r *TrustedSystemServiceRepository) SetReceivesOperatorNotifications(ctx context.Context, serviceAccountID string, receives bool) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE trusted_system_services SET receives_operator_notifications = $2 WHERE service_account_id = $1`,
		serviceAccountID, receives,
	)
	if err != nil {
		return fmt.Errorf("repo: set receives operator notifications: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Revoke removes serviceAccountID's trusted system service registration.
// Like PlatformOperatorRepository.Revoke, it is idempotent - revoking a
// ServiceAccount that was never (or is no longer) registered is a no-op
// rather than an error.
func (r *TrustedSystemServiceRepository) Revoke(ctx context.Context, serviceAccountID string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM trusted_system_services WHERE service_account_id = $1`, serviceAccountID)
	if err != nil {
		return fmt.Errorf("repo: revoke trusted system service: %w", err)
	}
	return nil
}

// List returns up to pageSize registered trusted system services ordered by
// service_account_id, starting after pageToken (the previous page's last id,
// or "" for the first page) - same keyset pagination convention as
// PlatformOperatorRepository.List.
func (r *TrustedSystemServiceRepository) List(ctx context.Context, pageSize int, pageToken string) (services []TrustedSystemService, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT service_account_id, granted_by, granted_at, service_name, operator_endpoint, service_group, receives_operator_notifications FROM trusted_system_services WHERE ($2 = '' OR service_account_id > $2::uuid) ORDER BY service_account_id LIMIT $1`,
		pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list trusted system services: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var s TrustedSystemService
		if err := rows.Scan(&s.ServiceAccountID, &s.GrantedBy, &s.GrantedAt, &s.ServiceName, &s.OperatorEndpoint, &s.ServiceGroup, &s.ReceivesOperatorNotifications); err != nil {
			return nil, "", fmt.Errorf("repo: scan trusted system service: %w", err)
		}
		services = append(services, s)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list trusted system services: %w", err)
	}

	if len(services) == pageSize && pageSize > 0 {
		nextPageToken = services[len(services)-1].ServiceAccountID
	}
	return services, nextPageToken, nil
}

// GetByServiceName resolves a trusted system service registered under
// serviceName (ADR-0029/0030's "service name -> endpoint" registry lookup).
// Returns ErrNotFound if no trusted system service has that service_name
// set.
func (r *TrustedSystemServiceRepository) GetByServiceName(ctx context.Context, serviceName string) (TrustedSystemService, error) {
	var s TrustedSystemService
	err := r.db.QueryRow(ctx,
		`SELECT service_account_id, granted_by, granted_at, service_name, operator_endpoint, service_group, receives_operator_notifications FROM trusted_system_services WHERE service_name = $1`,
		serviceName,
	).Scan(&s.ServiceAccountID, &s.GrantedBy, &s.GrantedAt, &s.ServiceName, &s.OperatorEndpoint, &s.ServiceGroup, &s.ReceivesOperatorNotifications)
	if errors.Is(err, pgx.ErrNoRows) {
		return TrustedSystemService{}, ErrNotFound
	}
	if err != nil {
		return TrustedSystemService{}, fmt.Errorf("repo: get trusted system service by name: %w", err)
	}
	return s, nil
}

// GetByServiceAccountID resolves the registry row for serviceAccountID. It
// backs the token hook's platform status claims (ADR-0049): a ServiceAccount
// is a trusted system service only if it is registered here by id, never by
// name. Returns ErrNotFound if serviceAccountID is not registered.
func (r *TrustedSystemServiceRepository) GetByServiceAccountID(ctx context.Context, serviceAccountID string) (TrustedSystemService, error) {
	var s TrustedSystemService
	err := r.db.QueryRow(ctx,
		`SELECT service_account_id, granted_by, granted_at, service_name, operator_endpoint, service_group, receives_operator_notifications FROM trusted_system_services WHERE service_account_id = $1`,
		serviceAccountID,
	).Scan(&s.ServiceAccountID, &s.GrantedBy, &s.GrantedAt, &s.ServiceName, &s.OperatorEndpoint, &s.ServiceGroup, &s.ReceivesOperatorNotifications)
	if errors.Is(err, pgx.ErrNoRows) {
		return TrustedSystemService{}, ErrNotFound
	}
	if err != nil {
		return TrustedSystemService{}, fmt.Errorf("repo: get trusted system service by service account id: %w", err)
	}
	return s, nil
}

// ServiceDependency is one lifecycle dependency edge (ADR-0075 Decision 5).
// Kind is "HARD", "SOFT" or "CLEANUP".
type ServiceDependency struct {
	ServiceName string `json:"service_name"`
	Kind        string `json:"kind"`
}

// ServiceLifecycle is a service's self-declared lifecycle (ADR-0075):
// Enablement is "ALWAYS_ON" or "OPT_IN".
type ServiceLifecycle struct {
	Enablement             string
	DependsOn              []ServiceDependency
	HandlesProjectDeletion bool
	// GrantableRoles are the predefined roles the service may grant to its own
	// service group (ADR-0098).
	GrantableRoles []string
	// Description is the service's one-line summary of what it does.
	Description string
}

// RegisteredService is a named registry row together with its lifecycle.
type RegisteredService struct {
	ServiceName      string
	OperatorEndpoint string
	Lifecycle        ServiceLifecycle
}

// SetLifecycle stores lifecycle on the row registered under serviceName,
// overwriting any earlier declaration (InitializeServiceCatalog is re-runnable).
// Returns ErrNotFound if no row has that service_name.
func (r *TrustedSystemServiceRepository) SetLifecycle(ctx context.Context, serviceName string, lifecycle ServiceLifecycle) error {
	dependsOn := lifecycle.DependsOn
	if dependsOn == nil {
		dependsOn = []ServiceDependency{}
	}
	encoded, err := json.Marshal(dependsOn)
	if err != nil {
		return fmt.Errorf("repo: encode depends_on: %w", err)
	}
	grantableRoles := lifecycle.GrantableRoles
	if grantableRoles == nil {
		grantableRoles = []string{}
	}
	encodedRoles, err := json.Marshal(grantableRoles)
	if err != nil {
		return fmt.Errorf("repo: encode grantable_roles: %w", err)
	}
	tag, err := r.db.Exec(ctx,
		`UPDATE trusted_system_services SET enablement = NULLIF($2, ''), depends_on = $3::jsonb, handles_project_deletion = $4, grantable_roles = $5::jsonb, description = $6 WHERE service_name = $1`,
		serviceName, lifecycle.Enablement, string(encoded), lifecycle.HandlesProjectDeletion, string(encodedRoles), lifecycle.Description,
	)
	if err != nil {
		return fmt.Errorf("repo: set lifecycle for %q: %w", serviceName, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// OptInServices returns the sorted names of the services that declared
// enablement OPT_IN (ADR-0075) - the ones a Project must enable before using
// them, and so the ones IAM Authz masks for a Project that has not (ADR-0100).
// ALWAYS_ON services and services that have not declared a lifecycle yet are
// not included.
func (r *TrustedSystemServiceRepository) OptInServices(ctx context.Context) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT service_name FROM trusted_system_services WHERE service_name IS NOT NULL AND enablement = 'OPT_IN' ORDER BY service_name`)
	if err != nil {
		return nil, fmt.Errorf("repo: list opt-in services: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("repo: scan opt-in service: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list opt-in services: %w", err)
	}
	return out, nil
}

// ListLifecycles returns every named registry row with its lifecycle, ordered
// by service_name (the input to ListRegisteredServices and to the dependency
// cycle check). Rows without a service_name are omitted.
func (r *TrustedSystemServiceRepository) ListLifecycles(ctx context.Context) ([]RegisteredService, error) {
	rows, err := r.db.Query(ctx,
		`SELECT service_name, COALESCE(operator_endpoint, ''), COALESCE(enablement, ''), depends_on, handles_project_deletion, grantable_roles, description
		 FROM trusted_system_services WHERE service_name IS NOT NULL ORDER BY service_name`)
	if err != nil {
		return nil, fmt.Errorf("repo: list lifecycles: %w", err)
	}
	defer rows.Close()

	var out []RegisteredService
	for rows.Next() {
		var s RegisteredService
		var dependsOn, grantableRoles []byte
		if err := rows.Scan(&s.ServiceName, &s.OperatorEndpoint, &s.Lifecycle.Enablement, &dependsOn, &s.Lifecycle.HandlesProjectDeletion, &grantableRoles, &s.Lifecycle.Description); err != nil {
			return nil, fmt.Errorf("repo: scan lifecycle: %w", err)
		}
		if err := json.Unmarshal(dependsOn, &s.Lifecycle.DependsOn); err != nil {
			return nil, fmt.Errorf("repo: decode depends_on for %q: %w", s.ServiceName, err)
		}
		if len(s.Lifecycle.DependsOn) == 0 {
			s.Lifecycle.DependsOn = nil
		}
		if err := json.Unmarshal(grantableRoles, &s.Lifecycle.GrantableRoles); err != nil {
			return nil, fmt.Errorf("repo: decode grantable_roles for %q: %w", s.ServiceName, err)
		}
		if len(s.Lifecycle.GrantableRoles) == 0 {
			s.Lifecycle.GrantableRoles = nil
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list lifecycles: %w", err)
	}
	return out, nil
}

// GrantableRoles returns the predefined roles serviceName declared it may grant
// to its own service group (ADR-0098); empty until the service's catalog has been
// pulled. Returns ErrNotFound if no row has that service_name.
func (r *TrustedSystemServiceRepository) GrantableRoles(ctx context.Context, serviceName string) ([]string, error) {
	var encoded []byte
	err := r.db.QueryRow(ctx, `SELECT grantable_roles FROM trusted_system_services WHERE service_name = $1`, serviceName).Scan(&encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("repo: get grantable roles for %q: %w", serviceName, err)
	}
	var roles []string
	if err := json.Unmarshal(encoded, &roles); err != nil {
		return nil, fmt.Errorf("repo: decode grantable_roles for %q: %w", serviceName, err)
	}
	return roles, nil
}

// FilterRegistered returns those of serviceAccountIDs that are registered
// trusted system services, in one query. IDs that are not registered (or not
// valid UUIDs) are simply absent from the result.
func (r *TrustedSystemServiceRepository) FilterRegistered(ctx context.Context, serviceAccountIDs []string) ([]string, error) {
	if len(serviceAccountIDs) == 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx,
		`SELECT service_account_id FROM trusted_system_services WHERE service_account_id = ANY($1::uuid[])`,
		serviceAccountIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: filter registered trusted system services: %w", err)
	}
	defer rows.Close()
	var registered []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("repo: scan registered trusted system service: %w", err)
		}
		registered = append(registered, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: filter registered trusted system services: %w", err)
	}
	return registered, nil
}
