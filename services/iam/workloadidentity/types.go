// Package workloadidentity implements IAM's Workload Identity federation
// (ADR-0063, ADR-0067): a tenant workload presents its Kubernetes projected
// ServiceAccountToken, IAM verifies it and finds the WorkloadIdentityBinding
// that maps it to a Minerva ServiceAccount, and Hydra (RFC 7523 JWT Bearer
// grant) mints the access token. IAM never signs tokens itself.
package workloadidentity

import "errors"

var (
	// ErrInvalidToken means the projected token failed verification
	// (signature, alg, iss, aud, exp or sub).
	ErrInvalidToken = errors.New("workloadidentity: invalid token")
	// ErrBindingNotFound means no WorkloadIdentityBinding matches.
	ErrBindingNotFound = errors.New("workloadidentity: binding not found")
	// ErrUnauthenticated is what ExchangeService returns for every
	// caller-attributable failure. Invalid token, unknown binding and
	// audience mismatch are deliberately indistinguishable so a probing
	// workload learns nothing about which bindings exist.
	ErrUnauthenticated = errors.New("workloadidentity: unauthenticated")
	// ErrUnknownCluster means a binding named a workload cluster that is not
	// registered (ADR-0097).
	ErrUnknownCluster = errors.New("workloadidentity: unknown cluster")
	// ErrInvalidBinding means a binding request had empty required fields.
	ErrInvalidBinding = errors.New("workloadidentity: invalid binding")
	// ErrBindingAlreadyExists means (issuer, subject) is already bound.
	ErrBindingAlreadyExists = errors.New("workloadidentity: binding already exists")
)

// Binding maps a workload's OIDC identity (issuer, subject, audience) to the
// Minerva ServiceAccount it acts as. It carries no roles: permissions come
// from ordinary RoleBindings on the ServiceAccount (ADR-0063 Decision 3).
type Binding struct {
	ID               string
	ServiceAccountID string
	Issuer           string
	Subject          string
	Audience         string
	// HydraGrantID is the id of the JWT Bearer trust relationship registered
	// in Hydra for (Issuer, Subject) (ADR-0067). Empty until registered.
	HydraGrantID string
}

// AccessToken is the Hydra-issued token returned to the workload.
type AccessToken struct {
	Value            string
	ExpiresInSeconds int64
}

// VerifiedToken is what a projected token asserted, after verification.
type VerifiedToken struct {
	Issuer   string
	Subject  string
	Audience []string
}
