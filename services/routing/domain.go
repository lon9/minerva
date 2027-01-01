package routing

import "time"

// Target is the workload a domain serves: an Application or a Function
// (ADR-0112). Kind is routingrepo.TargetKindApplication or TargetKindFunction;
// the zero value means "no target" (an absent list filter).
type Target struct {
	Kind string
	ID   string
}

// DNSRecord is one record the domain owner must publish.
type DNSRecord struct {
	Type  string
	Name  string
	Value string
}

// CreateInput is the input of CreateCustomDomain. Hostname is as the caller
// typed it; the service normalizes it.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	Target        Target
	Hostname      string
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
	// TaskID is the Task that will own the domain (ADR-0157), "" for none.
	TaskID string
}

// ListInput is the input of ListCustomDomains. An empty EnvironmentID, a zero
// Target and an empty Hostname do not filter. Hostname is as the caller typed
// it; the service normalizes it.
type ListInput struct {
	ProjectID     string
	EnvironmentID string
	Target        Target
	Hostname      string
	PageSize      int
	PageToken     string
}

// DomainView is a custom domain as the API presents it: the Postgres row plus
// what is derived for the caller (DNS instructions, certificate expiry read
// from the CustomDomain CRD).
type DomainView struct {
	// TaskID is the Task that owns the claim (ADR-0157), "" if none.
	TaskID        string
	ID            string
	ProjectID     string
	EnvironmentID string
	Target        Target
	Hostname      string
	State         State
	DNSRecords    []DNSRecord
	// LastCheck is nil before the first DNS check.
	LastCheck     *DomainCheck
	FailureReason string
	// CertificateNotAfter is nil until a certificate has been issued.
	CertificateNotAfter *time.Time
	CreatedAt           time.Time
	// VerifiedAt is nil until DNS verification first succeeded.
	VerifiedAt *time.Time
	// Labels holds the reserved paas.dev/managed-by label; never nil.
	Labels map[string]string
}
