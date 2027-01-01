package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"sync"
	"time"
	"uuid"

	"golang.org/x/net/publicsuffix"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200

	// Provisional limits (routing-service-design.md 7章); spike S3 decides the real ones.
	defaultMaxPerProject   = 20
	defaultMaxPerTarget    = 10
	defaultVerifyPerMinute = 10

	verifyWindow = time.Minute
)

// DomainStore is the slice of routingrepo.CustomDomainRepository the tenant
// API uses.
type DomainStore interface {
	Create(ctx context.Context, n routingrepo.NewCustomDomain) (routingrepo.CustomDomain, error)
	Get(ctx context.Context, projectID, id string) (routingrepo.CustomDomain, error)
	List(ctx context.Context, f routingrepo.ListFilter, pageSize int, pageToken string) ([]routingrepo.CustomDomain, string, error)
	CountLive(ctx context.Context, f routingrepo.ListFilter) (int, error)
	RecordCheck(ctx context.Context, id, state string, lastCheck []byte, nextCheckAt time.Time) error
	SetState(ctx context.Context, id, state, reason string, deletedAt *time.Time) error
	UpdateLabels(ctx context.Context, projectID, id string, labels, expected map[string]string) (routingrepo.CustomDomain, error)
	ListByTask(ctx context.Context, projectID, taskID string) ([]routingrepo.CustomDomain, error)
}

// TargetInfo is what a domain needs to know about its target.
type TargetInfo struct {
	// Hostname is the target's default hostname, the CNAME target for a subdomain.
	Hostname string
}

// TargetDirectory looks up the kind=web Application or Function a domain would
// serve. It returns ErrTargetNotFound for a missing target (or one in an
// environment of another project) and ErrNotWebApplication for a worker.
type TargetDirectory interface {
	Lookup(ctx context.Context, projectID, environmentID string, target Target) (TargetInfo, error)
}

// ClusterResolver resolves the workload cluster a Project runs on (ADR-0097).
type ClusterResolver interface {
	ClusterID(ctx context.Context, projectID string) (string, error)
}

// CertificateReader reads the certificate expiry from the domain's CustomDomain
// CRD in the workload cluster. nil means no certificate has been issued yet.
type CertificateReader interface {
	CertificateNotAfter(ctx context.Context, d routingrepo.CustomDomain) (*time.Time, error)
}

// Blocklist answers whether an operator blocked a hostname (design 6.).
type Blocklist interface {
	IsBlocked(ctx context.Context, hostname string) (bool, error)
}

// Service implements the tenant-facing custom domain operations. Certs and
// Blocklist are optional.
type Service struct {
	Store     DomainStore
	Targets   TargetDirectory
	Clusters  ClusterResolver
	Certs     CertificateReader
	Blocklist Blocklist
	Policy    HostnamePolicy
	Checker   *Checker
	Realizer  Realizer
	Now       func() time.Time

	// MaxPerProject, MaxPerTarget and VerifyPerMinute default to 20, 10 and 10.
	MaxPerProject   int
	MaxPerTarget    int
	VerifyPerMinute int

	mu       sync.Mutex
	verifies map[string][]time.Time
}

var _ domainOps = (*Service)(nil)

// CreateCustomDomain claims a hostname for a kind=web Application or a Function. The claim
// starts in PENDING_DNS and reserves nothing until DNS verification passes.
func (s *Service) CreateCustomDomain(ctx context.Context, in CreateInput) (DomainView, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return DomainView{}, err
	}
	if err := validateTarget(in.Target); err != nil {
		return DomainView{}, err
	}
	if err := validateLabels(in.Labels); err != nil {
		return DomainView{}, err
	}
	hostname, err := s.Policy.Normalize(in.Hostname)
	if err != nil {
		return DomainView{}, err
	}
	if err := s.checkNotBlocked(ctx, hostname); err != nil {
		return DomainView{}, err
	}
	if _, err := s.Targets.Lookup(ctx, in.ProjectID, in.EnvironmentID, in.Target); err != nil {
		return DomainView{}, err
	}
	if err := s.checkLimits(ctx, in); err != nil {
		return DomainView{}, err
	}
	clusterID, err := s.Clusters.ClusterID(ctx, in.ProjectID)
	if err != nil {
		return DomainView{}, fmt.Errorf("routing: resolve cluster of project %s: %w", in.ProjectID, err)
	}
	token, err := NewVerificationToken()
	if err != nil {
		return DomainView{}, err
	}
	row, err := s.Store.Create(ctx, routingrepo.NewCustomDomain{
		TaskID:    in.TaskID,
		ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID, TargetKind: in.Target.Kind, TargetID: in.Target.ID,
		ClusterID: clusterID, Hostname: hostname, VerificationToken: token, Labels: in.Labels,
	})
	if err != nil {
		return DomainView{}, err
	}
	return s.view(ctx, row)
}

func (s *Service) checkNotBlocked(ctx context.Context, hostname string) error {
	if s.Blocklist == nil {
		return nil
	}
	blocked, err := s.Blocklist.IsBlocked(ctx, hostname)
	if err != nil {
		return fmt.Errorf("routing: check blocklist: %w", err)
	}
	if blocked {
		return ErrHostnameBlocked
	}
	return nil
}

func (s *Service) checkLimits(ctx context.Context, in CreateInput) error {
	perProject := orDefault(s.MaxPerProject, defaultMaxPerProject)
	perTarget := orDefault(s.MaxPerTarget, defaultMaxPerTarget)

	n, err := s.Store.CountLive(ctx, routingrepo.ListFilter{ProjectID: in.ProjectID})
	if err != nil {
		return err
	}
	if n >= perProject {
		return fmt.Errorf("%w: the project already has %d of %d custom domains", ErrLimitExceeded, n, perProject)
	}
	n, err = s.Store.CountLive(ctx, routingrepo.ListFilter{ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID, TargetKind: in.Target.Kind, TargetID: in.Target.ID})
	if err != nil {
		return err
	}
	if n >= perTarget {
		return fmt.Errorf("%w: %s may have %d custom domains", ErrLimitExceeded, targetNounWithArticle(in.Target.Kind), perTarget)
	}
	return nil
}

// UpdateCustomDomainLabels replaces the labels of one domain of the project
// (ADR-0130 decision 16). Nothing else about a domain can change: the hostname
// and the target are fixed at creation. A domain of another project is reported
// as missing, like Get.
func (s *Service) UpdateCustomDomainLabels(ctx context.Context, projectID, domainID string, labels map[string]string, tag string) (DomainView, error) {
	if err := validateLabels(labels); err != nil {
		return DomainView{}, err
	}
	current, err := s.get(ctx, projectID, domainID)
	if err != nil {
		return DomainView{}, err
	}
	if err := etag.Check(DomainETag(current.Labels), tag); err != nil {
		return DomainView{}, err
	}
	row, err := s.Store.UpdateLabels(ctx, projectID, domainID, labels, current.Labels)
	if errors.Is(err, routingrepo.ErrNotFound) {
		return DomainView{}, ErrDomainNotFound
	}
	if err != nil {
		return DomainView{}, err
	}
	return s.view(ctx, row)
}

// DomainETag covers what UpdateCustomDomain can change. The verification loop
// keeps writing the row, so no version of the row would do.
func DomainETag(labels map[string]string) string {
	return etag.FromContent(labels)
}

func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	return nil
}

// GetCustomDomain returns one domain of the project.
func (s *Service) GetCustomDomain(ctx context.Context, projectID, domainID string) (DomainView, error) {
	row, err := s.get(ctx, projectID, domainID)
	if err != nil {
		return DomainView{}, err
	}
	return s.view(ctx, row)
}

// ListCustomDomains pages through the project's live domains. The DNS
// instructions of pending domains are left out (they cost a lookup each);
// GetCustomDomain returns them.
func (s *Service) ListCustomDomains(ctx context.Context, in ListInput) ([]DomainView, string, error) {
	if !isUUID(in.ProjectID) {
		return nil, "", invalidArgument("project_id is malformed")
	}
	if in.EnvironmentID != "" && !isUUID(in.EnvironmentID) {
		return nil, "", invalidArgument("environment_id is malformed")
	}
	if in.Target != (Target{}) {
		if err := validateTarget(in.Target); err != nil {
			return nil, "", err
		}
	}
	if in.PageToken != "" && !isUUID(in.PageToken) {
		return nil, "", invalidArgument("page_token is malformed")
	}
	var hostname string
	if in.Hostname != "" {
		var err error
		if hostname, err = s.Policy.Normalize(in.Hostname); err != nil {
			return nil, "", err
		}
	}
	rows, next, err := s.Store.List(ctx,
		routingrepo.ListFilter{ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID, TargetKind: in.Target.Kind, TargetID: in.Target.ID, Hostname: hostname},
		apipage.Clamp(in.PageSize, defaultPageSize, maxPageSize), in.PageToken)
	if err != nil {
		return nil, "", err
	}
	views := make([]DomainView, len(rows))
	for i, row := range rows {
		if views[i], err = s.baseView(ctx, row); err != nil {
			return nil, "", err
		}
	}
	return views, next, nil
}

// VerifyCustomDomain re-checks DNS now. It records the outcome but never
// promotes the domain: moving PENDING_DNS to PROVISIONING resolves competing
// claims and writes the CRD, which only the verification worker does. A claim
// that passes is made due at once so the worker takes it within moments.
func (s *Service) VerifyCustomDomain(ctx context.Context, projectID, domainID string) (DomainView, error) {
	row, err := s.get(ctx, projectID, domainID)
	if err != nil {
		return DomainView{}, err
	}
	state := State(row.State)
	switch state {
	case StatePendingDNS, StateActive, StateDNSMisconfigured:
	default:
		return DomainView{}, fmt.Errorf("%w: domain is %s", ErrInvalidState, state)
	}
	if !s.allowVerify(projectID) {
		return DomainView{}, ErrRateLimited
	}

	check, err := s.Checker.Check(ctx, row.Hostname, row.VerificationToken)
	if err != nil {
		return DomainView{}, fmt.Errorf("routing: verify %s: %w", row.ID, err)
	}
	age := s.Now().Sub(row.CreatedAt)
	next := state
	delay := NextCheckDelay(state, age)
	if state == StatePendingDNS {
		if check.Verified() {
			delay = 0
		}
	} else {
		next = AfterCheck(state, check, age)
	}
	raw, err := json.Marshal(check)
	if err != nil {
		return DomainView{}, fmt.Errorf("routing: marshal check: %w", err)
	}
	if err := s.Store.RecordCheck(ctx, row.ID, string(next), raw, s.Now().Add(delay)); err != nil {
		return DomainView{}, err
	}
	return s.GetCustomDomain(ctx, projectID, domainID)
}

// allowVerify counts one VerifyCustomDomain against the project's sliding
// one-minute budget.
func (s *Service) allowVerify(projectID string) bool {
	limit := orDefault(s.VerifyPerMinute, defaultVerifyPerMinute)
	now := s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.verifies == nil {
		s.verifies = map[string][]time.Time{}
	}
	var recent []time.Time
	for _, t := range s.verifies[projectID] {
		if now.Sub(t) < verifyWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= limit {
		s.verifies[projectID] = recent
		return false
	}
	s.verifies[projectID] = append(recent, now)
	return true
}

// DeleteCustomDomain stops serving the domain at once. A domain that was never
// served is released immediately; a served one goes through DELETING so its
// hostname stays held until the CustomDomain CRD (and with it the route) is
// really gone. Deleting a released domain is a no-op.
func (s *Service) DeleteCustomDomain(ctx context.Context, projectID, domainID string) (DomainView, error) {
	row, err := s.get(ctx, projectID, domainID)
	if err != nil {
		return DomainView{}, err
	}
	now := s.Now()
	switch State(row.State) {
	case StateReleased:
		return s.view(ctx, row)
	case StatePendingDNS, StateExpired:
		if err := s.Store.SetState(ctx, row.ID, string(StateReleased), "", &now); err != nil {
			return DomainView{}, err
		}
	default:
		if err := s.Store.SetState(ctx, row.ID, string(StateDeleting), "", nil); err != nil {
			return DomainView{}, err
		}
		if err := s.Realizer.Unrealize(ctx, row); err != nil {
			return DomainView{}, fmt.Errorf("routing: remove custom domain %s from the cluster: %w", row.ID, err)
		}
		if err := s.Store.SetState(ctx, row.ID, string(StateReleased), "", &now); err != nil {
			return DomainView{}, err
		}
	}
	return s.GetCustomDomain(ctx, projectID, domainID)
}

// PurgeProject releases every live domain of a deleted project (ADR-0075
// Decision 3). It is idempotent: released domains are not listed, so a repeated
// call only retries what is left. remaining is what the call could not release
// yet; the first failure stops the purge and is returned.
func (s *Service) PurgeProject(ctx context.Context, projectID string) (remaining int, err error) {
	if !isUUID(projectID) {
		return 0, invalidArgument("project_id is malformed")
	}
	var rows []routingrepo.CustomDomain
	for token := ""; ; {
		page, next, err := s.Store.List(ctx, routingrepo.ListFilter{ProjectID: projectID}, maxPageSize, token)
		if err != nil {
			return 0, err
		}
		rows = append(rows, page...)
		if next == "" {
			break
		}
		token = next
	}
	for i, row := range rows {
		if _, err := s.DeleteCustomDomain(ctx, projectID, row.ID); err != nil {
			return len(rows) - i, err
		}
	}
	return 0, nil
}

func (s *Service) get(ctx context.Context, projectID, domainID string) (routingrepo.CustomDomain, error) {
	if !isUUID(projectID) {
		return routingrepo.CustomDomain{}, invalidArgument("project_id is malformed")
	}
	if !isUUID(domainID) {
		// A malformed id cannot exist; answer like a missing one.
		return routingrepo.CustomDomain{}, ErrDomainNotFound
	}
	row, err := s.Store.Get(ctx, projectID, domainID)
	if errors.Is(err, routingrepo.ErrNotFound) {
		return routingrepo.CustomDomain{}, ErrDomainNotFound
	}
	return row, err
}

// view is baseView plus the DNS instructions a domain that still needs DNS
// changes must show.
func (s *Service) view(ctx context.Context, row routingrepo.CustomDomain) (DomainView, error) {
	v, err := s.baseView(ctx, row)
	if err != nil {
		return DomainView{}, err
	}
	switch v.State {
	case StatePendingDNS, StateDNSMisconfigured:
		if v.DNSRecords, err = s.dnsRecords(ctx, row); err != nil {
			return DomainView{}, err
		}
	}
	return v, nil
}

func (s *Service) baseView(ctx context.Context, row routingrepo.CustomDomain) (DomainView, error) {
	v := DomainView{
		TaskID: row.TaskID,
		ID:     row.ID, ProjectID: row.ProjectID, EnvironmentID: row.EnvironmentID,
		Target:   Target{Kind: row.TargetKind, ID: row.TargetID},
		Hostname: row.Hostname, State: State(row.State), FailureReason: row.FailureReason,
		CreatedAt: row.CreatedAt, VerifiedAt: row.VerifiedAt, Labels: managedlabel.OrEmpty(row.Labels),
	}
	if len(row.LastCheck) > 0 {
		var c DomainCheck
		if err := json.Unmarshal(row.LastCheck, &c); err != nil {
			return DomainView{}, fmt.Errorf("routing: decode last check of %s: %w", row.ID, err)
		}
		v.LastCheck = &c
	}
	if s.Certs != nil && servesTraffic(v.State) {
		notAfter, err := s.Certs.CertificateNotAfter(ctx, row)
		if err != nil {
			return DomainView{}, fmt.Errorf("routing: read certificate of %s: %w", row.ID, err)
		}
		v.CertificateNotAfter = notAfter
	}
	return v, nil
}

func servesTraffic(s State) bool {
	switch s {
	case StateProvisioning, StateActive, StateDNSMisconfigured:
		return true
	}
	return false
}

// dnsRecords lists what the owner must publish: the ownership TXT, and the
// routing target - a CNAME to the target's default hostname for a
// subdomain, or the cluster entry-point addresses for an apex, where CNAME is
// not allowed.
func (s *Service) dnsRecords(ctx context.Context, row routingrepo.CustomDomain) ([]DNSRecord, error) {
	name, value := ChallengeRecord(row.Hostname, row.VerificationToken)
	records := []DNSRecord{{Type: "TXT", Name: name, Value: value}}

	if isApex(row.Hostname) {
		addrs, err := s.Checker.Resolver.LookupAddrs(ctx, s.Checker.ProbeHost)
		if err != nil {
			return nil, fmt.Errorf("routing: resolve entry points: %w", err)
		}
		return append(records, addressRecords(row.Hostname, addrs)...), nil
	}
	target, err := s.Targets.Lookup(ctx, row.ProjectID, row.EnvironmentID, Target{Kind: row.TargetKind, ID: row.TargetID})
	switch {
	case errors.Is(err, ErrTargetNotFound), errors.Is(err, ErrNotWebApplication):
		// The target is gone: nothing to point at, the sweep releases the claim.
		return records, nil
	case err != nil:
		return nil, err
	}
	return append(records, DNSRecord{Type: "CNAME", Name: row.Hostname, Value: target.Hostname}), nil
}

func addressRecords(hostname string, addrs []netip.Addr) []DNSRecord {
	sorted := make([]netip.Addr, len(addrs))
	for i, a := range addrs {
		sorted[i] = a.Unmap()
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Less(sorted[j]) })
	out := make([]DNSRecord, len(sorted))
	for i, a := range sorted {
		kind := "A"
		if a.Is6() {
			kind = "AAAA"
		}
		out[i] = DNSRecord{Type: kind, Name: hostname, Value: a.String()}
	}
	return out
}

func isApex(hostname string) bool {
	registrable, err := publicsuffix.EffectiveTLDPlusOne(hostname)
	return err == nil && registrable == hostname
}

// validateTarget checks the id's format for its kind (the prefix differs).
func validateTarget(t Target) error {
	switch t.Kind {
	case routingrepo.TargetKindApplication:
		if !workloadid.Valid(workloadid.Application, t.ID) {
			return invalidArgument("application_id is malformed")
		}
	case routingrepo.TargetKindFunction:
		if !workloadid.Valid(workloadid.Function, t.ID) {
			return invalidArgument("function_id is malformed")
		}
	default:
		return invalidArgument("exactly one of application_id and function_id is required")
	}
	return nil
}

// targetNounWithArticle is targetNoun preceded by its indefinite article.
func targetNounWithArticle(kind string) string {
	if kind == routingrepo.TargetKindFunction {
		return "a function"
	}
	return "an application"
}

func validateScope(projectID, environmentID string) error {
	if !isUUID(projectID) {
		return invalidArgument("project_id is malformed")
	}
	if !isUUID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil && len(s) == 36
}

func orDefault(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// ResourceLimit is one count limit of a Project and how much of it is used
// (IMP-48).
type ResourceLimit struct {
	Resource string
	Limit    int
	Used     int
}

// GetLimits returns the Project's custom domain limit with the live count the
// create-time check compares it to. The per-target limit is not listed: it is
// a property of one Application or Function, and its refusal names the count.
func (s *Service) GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error) {
	n, err := s.Store.CountLive(ctx, routingrepo.ListFilter{ProjectID: projectID})
	if err != nil {
		return nil, err
	}
	return []ResourceLimit{{Resource: "custom_domains", Limit: orDefault(s.MaxPerProject, defaultMaxPerProject), Used: n}}, nil
}
