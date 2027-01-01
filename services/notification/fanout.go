package notification

import (
	"context"
	"fmt"
	"log/slog"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// listPageSize bounds each internal ListRoleBindings/ListGroupMembers/
// ListOperators page RecipientResolver fetches - an implementation detail,
// never surfaced to a notification-worker caller.
const listPageSize = 200

// roleBindingLister is the subset of iamv1.IamAdminServiceClient
// RecipientResolver needs to list a Project's RoleBindings (design doc
// 4.1節 step 1).
type roleBindingLister interface {
	ListRoleBindings(ctx context.Context, in *iamv1.ListRoleBindingsRequest, opts ...grpc.CallOption) (*iamv1.ListRoleBindingsResponse, error)
}

// groupMemberLister is the subset of iamv1.IamAdminServiceClient
// RecipientResolver needs to expand a GROUP principal into its members
// (design doc 4.1節, recursively for a Group nested inside another Group).
type groupMemberLister interface {
	ListGroupMembers(ctx context.Context, in *iamv1.ListGroupMembersRequest, opts ...grpc.CallOption) (*iamv1.ListGroupMembersResponse, error)
}

// operatorLister is the subset of iamv1.IamPlatformAdminServiceClient
// RecipientResolver needs for the OPERATOR scope (design doc 4.3節):
// the human Operators, plus the trusted system services flagged to receive
// OPERATOR-scope notifications (ADR-0126).
type operatorLister interface {
	ListOperators(ctx context.Context, in *iamv1.ListOperatorsRequest, opts ...grpc.CallOption) (*iamv1.ListOperatorsResponse, error)
	ListTrustedSystemServices(ctx context.Context, in *iamv1.ListTrustedSystemServicesRequest, opts ...grpc.CallOption) (*iamv1.ListTrustedSystemServicesResponse, error)
}

// permissionChecker is the subset of *pkg/authz.Client
// (IamAuthzServiceClient.CheckPermissionForPrincipals) RecipientResolver
// needs to filter PROJECT scope candidates down to holders of the
// notification-only permission (design doc 4.1節/4.2節). The bitmask/
// Group-hierarchy evaluation itself is never reimplemented here - this is
// the sole authority for "is this principal allowed". A single bulk RPC is
// used instead of one CheckPermission call per candidate - see
// the loadtest-notification-worker-publishevents record (git history)'s
// "PROJECT-scope Fan-out Measurement" section for the N+1 this replaced.
type permissionChecker interface {
	CheckPermissionForPrincipals(ctx context.Context, in *iamv1.CheckPermissionForPrincipalsRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionForPrincipalsResponse, error)
}

// notificationsReceivePermissionKey derives the fixed notification-only
// permission_key a source service's PROJECT-scope fan-out is filtered by
// (design doc 4.2節: "<service>.notifications.receive" - one per service,
// never event_type-specific, so no catalog lookup is needed here).
func notificationsReceivePermissionKey(sourceService string) string {
	return sourceService + ".notifications.receive"
}

// RecipientResolver implements design doc 4章's receiver-resolution
// algorithms. It never talks to Postgres itself (FanOutService is what
// writes what it resolves).
type RecipientResolver struct {
	roleBindings roleBindingLister
	groupMembers groupMemberLister
	operators    operatorLister
	permissions  permissionChecker
	metrics      Metrics
}

// NewRecipientResolver wires a RecipientResolver. metrics may be nil, in
// which case IAM Admin call counts (design doc 4.1節's low-frequency
// assumption) go unrecorded rather than panicking - matching
// NewIngestServer's nopMetrics default.
func NewRecipientResolver(roleBindings roleBindingLister, groupMembers groupMemberLister, operators operatorLister, permissions permissionChecker, metrics Metrics) *RecipientResolver {
	if metrics == nil {
		metrics = nopMetrics{}
	}
	return &RecipientResolver{
		roleBindings: roleBindings,
		groupMembers: groupMembers,
		operators:    operators,
		permissions:  permissions,
		metrics:      metrics,
	}
}

// ResolveProject implements design doc 4.1節 for one PROJECT-scope event:
// list projectID's RoleBindings, expand every GROUP principal into its
// members (recursively, so a Group nested inside another Group is still
// reached; a Group already expanded once is not re-expanded, which also
// makes a cycle harmless), dedupe, then keep only the candidates whose
// "<sourceService>.notifications.receive" permission CheckPermission grants
// on projectID.
func (r *RecipientResolver) ResolveProject(ctx context.Context, projectID, sourceService string) ([]string, error) {
	return memoize(ctx, [2]string{projectID, sourceService}, func() ([]string, error) {
		return r.resolveProject(ctx, projectID, sourceService)
	})
}

func (r *RecipientResolver) resolveProject(ctx context.Context, projectID, sourceService string) ([]string, error) {
	candidates, err := r.projectCandidates(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("notification: resolve project candidates for %s: %w", projectID, err)
	}
	if len(candidates) == 0 {
		return []string{}, nil
	}

	permissionKey := notificationsReceivePermissionKey(sourceService)
	resp, err := r.permissions.CheckPermissionForPrincipals(ctx, &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId:     projectID,
		Principals:    candidates,
		PermissionKey: permissionKey,
	})
	if err != nil {
		return nil, fmt.Errorf("notification: check permission %s for %d candidates: %w", permissionKey, len(candidates), err)
	}

	allowed := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if resp.GetAllowed()[candidate.GetPrincipalId()] {
			allowed = append(allowed, candidate.GetPrincipalId())
		}
	}
	return allowed, nil
}

// ResolveOperator implements design doc 4.3節: every registered Platform
// Operator, unfiltered (no permission check - Operators receive OPERATOR
// scope events uniformly), plus every trusted system service flagged
// receives_operator_notifications (ADR-0126), so event-driven platform
// automation running as a service account is delivered the same events.
func (r *RecipientResolver) ResolveOperator(ctx context.Context) ([]string, error) {
	userIDs, err := listAllPages(func(pageToken string) ([]string, string, error) {
		resp, err := r.operators.ListOperators(ctx, &iamv1.ListOperatorsRequest{PageSize: listPageSize, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.GetUserIds(), resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, fmt.Errorf("notification: list operators: %w", err)
	}
	services, err := listAllPages(func(pageToken string) ([]*iamv1.TrustedSystemService, string, error) {
		resp, err := r.operators.ListTrustedSystemServices(ctx, &iamv1.ListTrustedSystemServicesRequest{PageSize: listPageSize, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.GetTrustedSystemServices(), resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, fmt.Errorf("notification: list trusted system services: %w", err)
	}
	recipients := userIDs
	for _, svc := range services {
		if svc.GetReceivesOperatorNotifications() {
			recipients = append(recipients, svc.GetServiceAccountId())
		}
	}
	return recipients, nil
}

// projectCandidates lists projectID's RoleBindings and expands every GROUP
// principal, returning a deduped (by principal_id) slice of USER/
// SERVICE_ACCOUNT principals - the pre-filter candidate set design doc
// 4.1節 step 1/2 describes.
func (r *RecipientResolver) projectCandidates(ctx context.Context, projectID string) ([]*iamv1.Principal, error) {
	bindings, err := listAllPages(func(pageToken string) ([]*iamv1.RoleBinding, string, error) {
		r.metrics.IAMAdminCall(ctx, "ListRoleBindings")
		resp, err := r.roleBindings.ListRoleBindings(ctx, &iamv1.ListRoleBindingsRequest{ProjectId: projectID, PageSize: listPageSize, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.GetRoleBindings(), resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool, len(bindings))
	visitedGroups := make(map[string]bool)
	var candidates []*iamv1.Principal
	add := func(p *iamv1.Principal) {
		if seen[p.GetPrincipalId()] {
			return
		}
		seen[p.GetPrincipalId()] = true
		candidates = append(candidates, p)
	}
	for _, b := range bindings {
		p := b.GetPrincipal()
		if p.GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP {
			add(p)
			continue
		}
		members, err := r.expandGroup(ctx, p.GetPrincipalId(), visitedGroups)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			add(m)
		}
	}
	return candidates, nil
}

// expandGroup returns groupID's members, recursively expanding any nested
// GROUP member. visited tracks group IDs already expanded in this
// resolution - a group referenced by more than one RoleBinding (or nested
// under itself) is expanded at most once, which is also what makes a group
// hierarchy cycle terminate instead of looping forever.
func (r *RecipientResolver) expandGroup(ctx context.Context, groupID string, visited map[string]bool) ([]*iamv1.Principal, error) {
	if visited[groupID] {
		return nil, nil
	}
	visited[groupID] = true

	members, err := listAllPages(func(pageToken string) ([]*iamv1.Principal, string, error) {
		r.metrics.IAMAdminCall(ctx, "ListGroupMembers")
		resp, err := r.groupMembers.ListGroupMembers(ctx, &iamv1.ListGroupMembersRequest{GroupId: groupID, PageSize: listPageSize, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.GetMembers(), resp.GetNextPageToken(), nil
	})
	if err != nil {
		return nil, fmt.Errorf("notification: expand group %s: %w", groupID, err)
	}

	var out []*iamv1.Principal
	for _, m := range members {
		if m.GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP {
			out = append(out, m)
			continue
		}
		nested, err := r.expandGroup(ctx, m.GetPrincipalId(), visited)
		if err != nil {
			return nil, err
		}
		out = append(out, nested...)
	}
	return out, nil
}

// listAllPages eagerly walks every page fetch produces (RecipientResolver
// always needs the full list before it can filter or fan out, so there is
// no benefit to a lazy iterator here, unlike sdk/go/internal/paging's
// consumer-facing equivalent).
func listAllPages[T any](fetch func(pageToken string) ([]T, string, error)) ([]T, error) {
	var all []T
	pageToken := ""
	for {
		items, next, err := fetch(pageToken)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == "" {
			return all, nil
		}
		pageToken = next
	}
}

// recipientStore is the subset of *notificationrepo.RecipientRepository
// FanOutService needs.
type recipientStore interface {
	AddRecipients(ctx context.Context, eventID string, recipientIDs []string) error
}

// RecipientFanOut resolves and persists one event's notification_recipients
// (design doc 4章). FanOutWorker calls it for every stored PROJECT/OPERATOR
// scope event still marked pending, never PublishEvents itself -
// notificationrepo.RecipientRepository.AddRecipients is idempotent (ON
// CONFLICT DO NOTHING) specifically so a fan-out that partially failed on an
// earlier attempt converges on retry - and it is a no-op for PRINCIPAL/GLOBAL
// scope (design doc 4章: those never get a notification_recipients row,
// ListUnread resolves them directly).
type RecipientFanOut interface {
	FanOut(ctx context.Context, eventID string, e *notificationv1.NotificationEvent, sourceService string) error
}

// batchNotifier is the subset of *notificationrepo.EventRepository
// FanOutService needs: a single round trip that wakes every resolved
// recipient (design doc 6章), never a per-recipient Notify call - see
// FanOut's doc comment for why that loop was replaced.
type batchNotifier interface {
	NotifyBatch(ctx context.Context, recipientIDs []string) error
}

// FanOutService implements RecipientFanOut.
type FanOutService struct {
	resolver *RecipientResolver
	store    recipientStore
	notify   batchNotifier
	logger   *slog.Logger
}

// NewFanOutService wires a FanOutService. notify defaults to a no-op
// (matching IngestDeps.Notify's default) and logger to slog.Default().
func NewFanOutService(resolver *RecipientResolver, store recipientStore, notify batchNotifier, logger *slog.Logger) *FanOutService {
	if notify == nil {
		notify = nopNotifier{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &FanOutService{resolver: resolver, store: store, notify: notify, logger: logger}
}

func (f *FanOutService) FanOut(ctx context.Context, eventID string, e *notificationv1.NotificationEvent, sourceService string) error {
	var recipientIDs []string
	var err error
	switch e.GetScope() {
	case notificationv1.Scope_SCOPE_PROJECT:
		recipientIDs, err = f.resolver.ResolveProject(ctx, e.GetProjectId(), sourceService)
	case notificationv1.Scope_SCOPE_OPERATOR:
		recipientIDs, err = f.resolver.ResolveOperator(ctx)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("notification: resolve recipients for event %s: %w", eventID, err)
	}
	if err := f.store.AddRecipients(ctx, eventID, recipientIDs); err != nil {
		return fmt.Errorf("notification: add recipients for event %s: %w", eventID, err)
	}
	// Best-effort real-time wake for every resolved recipient in one round
	// trip (design doc 6章): a NotifyBatch failure is logged, never
	// propagated - notification_recipients is already durably written
	// above, so a missed wake only delays delivery instead of losing it.
	// Looping a per-recipient Notify call here previously cost the same
	// per-recipient round trip CreateBatch's doc comment describes for the
	// pre-batch per-event INSERT loop (the loadtest-notification-worker-publishevents record (git history)'s
	// Resolution section).
	if err := f.notify.NotifyBatch(ctx, recipientIDs); err != nil {
		f.logger.WarnContext(ctx, "notification-worker: real-time notify failed for fanned-out recipients, watchers will catch up via reconnect", "event_id", eventID, "recipient_count", len(recipientIDs), "error", err)
	}
	return nil
}
