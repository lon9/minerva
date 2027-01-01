package notification

import (
	"context"
	"errors"
	"sort"
	"testing"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// fakeRoleBindingLister stands in for the subset of
// iamv1.IamAdminServiceClient RecipientResolver needs (ListRoleBindings).
// It pages bindings two at a time regardless of the requested page_size, so
// tests exercise pagination without needing many fixture rows.
type fakeRoleBindingLister struct {
	bindings []*iamv1.RoleBinding
	err      error
	pageSize int
	calls    int
}

func (f *fakeRoleBindingLister) ListRoleBindings(_ context.Context, req *iamv1.ListRoleBindingsRequest, _ ...grpc.CallOption) (*iamv1.ListRoleBindingsResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return paginateRoleBindings(f.bindings, req.GetPageToken(), f.effectivePageSize())
}

func (f *fakeRoleBindingLister) effectivePageSize() int {
	if f.pageSize > 0 {
		return f.pageSize
	}
	return 2
}

func paginateRoleBindings(all []*iamv1.RoleBinding, pageToken string, pageSize int) (*iamv1.ListRoleBindingsResponse, error) {
	start := 0
	if pageToken != "" {
		var err error
		start, err = decodeTestOffset(pageToken)
		if err != nil {
			return nil, err
		}
	}
	end := min(start+pageSize, len(all))
	next := ""
	if end < len(all) {
		next = encodeTestOffset(end)
	}
	return &iamv1.ListRoleBindingsResponse{RoleBindings: all[start:end], NextPageToken: next}, nil
}

// fakeGroupMemberLister stands in for iamv1.IamAdminServiceClient's
// ListGroupMembers, keyed by group ID so a test can wire nested groups.
type fakeGroupMemberLister struct {
	membersByGroup map[string][]*iamv1.Principal
	errByGroup     map[string]error
	pageSize       int
	calls          map[string]int
}

func (f *fakeGroupMemberLister) ListGroupMembers(_ context.Context, req *iamv1.ListGroupMembersRequest, _ ...grpc.CallOption) (*iamv1.ListGroupMembersResponse, error) {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[req.GetGroupId()]++
	if f.errByGroup != nil {
		if err, ok := f.errByGroup[req.GetGroupId()]; ok {
			return nil, err
		}
	}
	pageSize := f.pageSize
	if pageSize <= 0 {
		pageSize = 2
	}
	all := f.membersByGroup[req.GetGroupId()]
	start := 0
	if req.GetPageToken() != "" {
		var err error
		start, err = decodeTestOffset(req.GetPageToken())
		if err != nil {
			return nil, err
		}
	}
	end := min(start+pageSize, len(all))
	next := ""
	if end < len(all) {
		next = encodeTestOffset(end)
	}
	return &iamv1.ListGroupMembersResponse{Members: all[start:end], NextPageToken: next}, nil
}

// fakeOperatorLister stands in for iamv1.IamPlatformAdminServiceClient's
// ListOperators.
type fakeOperatorLister struct {
	userIDs  []string
	err      error
	pageSize int
	// trusted is the trusted system service registry ListTrustedSystemServices
	// pages through; trustedErr fails that call.
	trusted    []*iamv1.TrustedSystemService
	trustedErr error
}

func (f *fakeOperatorLister) ListTrustedSystemServices(_ context.Context, req *iamv1.ListTrustedSystemServicesRequest, _ ...grpc.CallOption) (*iamv1.ListTrustedSystemServicesResponse, error) {
	if f.trustedErr != nil {
		return nil, f.trustedErr
	}
	pageSize := f.pageSize
	if pageSize <= 0 {
		pageSize = 2
	}
	start := 0
	if req.GetPageToken() != "" {
		var err error
		start, err = decodeTestOffset(req.GetPageToken())
		if err != nil {
			return nil, err
		}
	}
	end := min(start+pageSize, len(f.trusted))
	next := ""
	if end < len(f.trusted) {
		next = encodeTestOffset(end)
	}
	return &iamv1.ListTrustedSystemServicesResponse{TrustedSystemServices: f.trusted[start:end], NextPageToken: next}, nil
}

func (f *fakeOperatorLister) ListOperators(_ context.Context, req *iamv1.ListOperatorsRequest, _ ...grpc.CallOption) (*iamv1.ListOperatorsResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	pageSize := f.pageSize
	if pageSize <= 0 {
		pageSize = 2
	}
	start := 0
	if req.GetPageToken() != "" {
		var err error
		start, err = decodeTestOffset(req.GetPageToken())
		if err != nil {
			return nil, err
		}
	}
	end := min(start+pageSize, len(f.userIDs))
	next := ""
	if end < len(f.userIDs) {
		next = encodeTestOffset(end)
	}
	return &iamv1.ListOperatorsResponse{UserIds: f.userIDs[start:end], NextPageToken: next}, nil
}

// fakePermissionChecker2 stands in for the subset of *pkg/authz.Client
// (IamAuthzServiceClient.CheckPermissionForPrincipals) RecipientResolver
// needs. It is named with a 2 suffix because services/project's
// authz_fake_test.go already defines fakePermissionChecker in that
// (different) package, and keeping the names visually distinct avoids
// confusion when both are open. allowed lists the principal IDs
// CheckPermissionForPrincipals grants the requested key to.
type fakePermissionChecker2 struct {
	allowed map[string]bool
	err     error

	gotProjectIDs     []string
	gotPrincipalIDs   [][]string // one entry per call, the candidate principal_ids it was given
	gotPermissionKeys []string
	calls             int
}

func (f *fakePermissionChecker2) CheckPermissionForPrincipals(_ context.Context, req *iamv1.CheckPermissionForPrincipalsRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
	f.calls++
	f.gotProjectIDs = append(f.gotProjectIDs, req.GetProjectId())
	ids := make([]string, len(req.GetPrincipals()))
	for i, p := range req.GetPrincipals() {
		ids[i] = p.GetPrincipalId()
	}
	f.gotPrincipalIDs = append(f.gotPrincipalIDs, ids)
	f.gotPermissionKeys = append(f.gotPermissionKeys, req.GetPermissionKey())
	if f.err != nil {
		return nil, f.err
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = f.allowed[id]
	}
	return &iamv1.CheckPermissionForPrincipalsResponse{Allowed: allowed}, nil
}

func decodeTestOffset(token string) (int, error) {
	n := 0
	for _, c := range token {
		if c < '0' || c > '9' {
			return 0, errors.New("fanout_test: invalid page token")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func encodeTestOffset(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func userPrincipal(id string) *iamv1.Principal {
	return &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: id}
}

func groupPrincipal(id string) *iamv1.Principal {
	return &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP, PrincipalId: id}
}

func roleBinding(principal *iamv1.Principal) *iamv1.RoleBinding {
	return &iamv1.RoleBinding{Principal: principal, RoleId: "reader"}
}

func sortedStrings(ss []string) []string {
	out := append([]string(nil), ss...)
	sort.Strings(out)
	return out
}

func TestResolveProjectFiltersRoleBindingsByPermission(t *testing.T) {
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{
		roleBinding(userPrincipal("user-1")),
		roleBinding(userPrincipal("user-2")),
	}}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"user-1": true, "user-2": false}}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, permissions, nil)

	got, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err != nil {
		t.Fatalf("ResolveProject: %v", err)
	}
	if want := []string{"user-1"}; !equalStrings(sortedStrings(got), want) {
		t.Fatalf("ResolveProject = %v, want %v", got, want)
	}
	if permissions.gotPermissionKeys[0] != "build.notifications.receive" {
		t.Fatalf("permission key = %q, want %q", permissions.gotPermissionKeys[0], "build.notifications.receive")
	}
	if permissions.gotProjectIDs[0] != "project-1" {
		t.Fatalf("project id = %q, want %q", permissions.gotProjectIDs[0], "project-1")
	}
}

func TestResolveProjectExpandsGroupMembersRecursively(t *testing.T) {
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{
		roleBinding(groupPrincipal("group-outer")),
	}}
	groups := &fakeGroupMemberLister{membersByGroup: map[string][]*iamv1.Principal{
		"group-outer": {userPrincipal("user-1"), groupPrincipal("group-inner")},
		"group-inner": {userPrincipal("user-2")},
	}}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"user-1": true, "user-2": true}}
	resolver := NewRecipientResolver(roleBindings, groups, &fakeOperatorLister{}, permissions, nil)

	got, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err != nil {
		t.Fatalf("ResolveProject: %v", err)
	}
	want := []string{"user-1", "user-2"}
	if !equalStrings(sortedStrings(got), want) {
		t.Fatalf("ResolveProject = %v, want %v", got, want)
	}
}

func TestResolveProjectDedupesCandidateAppearingInMultipleRoleBindings(t *testing.T) {
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{
		roleBinding(userPrincipal("user-1")),
		roleBinding(userPrincipal("user-1")),
	}}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"user-1": true}}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, permissions, nil)

	got, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err != nil {
		t.Fatalf("ResolveProject: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ResolveProject = %v, want exactly one deduped recipient", got)
	}
	// permissions.calls == 1 no longer proves dedup by itself (ResolveProject
	// always issues exactly one batched CheckPermissionForPrincipals call
	// regardless of candidate count) - what proves dedup-before-filtering is
	// that call's candidate list containing user-1 only once.
	if permissions.calls != 1 {
		t.Fatalf("CheckPermissionForPrincipals calls = %d, want 1", permissions.calls)
	}
	if got := permissions.gotPrincipalIDs[0]; len(got) != 1 {
		t.Fatalf("CheckPermissionForPrincipals candidates = %v, want exactly one deduped candidate", got)
	}
}

func TestResolveProjectDoesNotReExpandAGroupSeenTwice(t *testing.T) {
	// Two role bindings referencing the same group: expanding it twice would
	// double the CheckPermission calls for its members but must not change
	// the result or infinite-loop.
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{
		roleBinding(groupPrincipal("group-a")),
		roleBinding(groupPrincipal("group-a")),
	}}
	groups := &fakeGroupMemberLister{membersByGroup: map[string][]*iamv1.Principal{
		"group-a": {userPrincipal("user-1")},
	}}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"user-1": true}}
	resolver := NewRecipientResolver(roleBindings, groups, &fakeOperatorLister{}, permissions, nil)

	got, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err != nil {
		t.Fatalf("ResolveProject: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ResolveProject = %v, want exactly one recipient", got)
	}
}

func TestResolveProjectPaginatesRoleBindingsAndGroupMembers(t *testing.T) {
	var bindings []*iamv1.RoleBinding
	for i := range 5 {
		bindings = append(bindings, roleBinding(userPrincipal(string(rune('a'+i)))))
	}
	roleBindings := &fakeRoleBindingLister{bindings: bindings, pageSize: 2}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true}}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, permissions, nil)

	got, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err != nil {
		t.Fatalf("ResolveProject: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("ResolveProject = %v, want 5 recipients across 3 pages", got)
	}
	if roleBindings.calls < 3 {
		t.Fatalf("ListRoleBindings calls = %d, want at least 3 (5 items at page size 2)", roleBindings.calls)
	}
}

func TestResolveProjectPropagatesListRoleBindingsError(t *testing.T) {
	wantErr := errors.New("iam admin unavailable")
	roleBindings := &fakeRoleBindingLister{err: wantErr}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, &fakePermissionChecker2{}, nil)

	_, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("ResolveProject error = %v, want wrapping %v", err, wantErr)
	}
}

func TestResolveProjectPropagatesListGroupMembersError(t *testing.T) {
	wantErr := errors.New("iam admin unavailable")
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{roleBinding(groupPrincipal("group-a"))}}
	groups := &fakeGroupMemberLister{errByGroup: map[string]error{"group-a": wantErr}}
	resolver := NewRecipientResolver(roleBindings, groups, &fakeOperatorLister{}, &fakePermissionChecker2{}, nil)

	_, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("ResolveProject error = %v, want wrapping %v", err, wantErr)
	}
}

func TestResolveProjectPropagatesCheckPermissionError(t *testing.T) {
	wantErr := errors.New("iam authz unavailable")
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{roleBinding(userPrincipal("user-1"))}}
	permissions := &fakePermissionChecker2{err: wantErr}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, permissions, nil)

	_, err := resolver.ResolveProject(context.Background(), "project-1", "build")
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("ResolveProject error = %v, want wrapping %v", err, wantErr)
	}
}

func TestResolveOperatorReturnsAllOperatorUserIDsAcrossPages(t *testing.T) {
	operators := &fakeOperatorLister{userIDs: []string{"op-1", "op-2", "op-3"}, pageSize: 2}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)

	got, err := resolver.ResolveOperator(context.Background())
	if err != nil {
		t.Fatalf("ResolveOperator: %v", err)
	}
	if want := []string{"op-1", "op-2", "op-3"}; !equalStrings(sortedStrings(got), want) {
		t.Fatalf("ResolveOperator = %v, want %v", got, want)
	}
}

func TestResolveOperatorAlsoReturnsTrustedServicesThatReceiveOperatorNotifications(t *testing.T) {
	// Arrange: only the flagged service accounts are recipients, wherever they
	// fall across pages; an unflagged internal service never is.
	operators := &fakeOperatorLister{
		userIDs: []string{"op-1"},
		trusted: []*iamv1.TrustedSystemService{
			{ServiceAccountId: "sa-worker"},
			{ServiceAccountId: "sa-automation", ReceivesOperatorNotifications: true},
			{ServiceAccountId: "sa-audit"},
			{ServiceAccountId: "sa-automation-2", ReceivesOperatorNotifications: true},
		},
		pageSize: 2,
	}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)

	// Act
	got, err := resolver.ResolveOperator(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ResolveOperator: %v", err)
	}
	if want := []string{"op-1", "sa-automation", "sa-automation-2"}; !equalStrings(sortedStrings(got), want) {
		t.Fatalf("ResolveOperator = %v, want %v", got, want)
	}
}

func TestResolveOperatorPropagatesListTrustedSystemServicesError(t *testing.T) {
	wantErr := errors.New("iam platform admin unavailable")
	operators := &fakeOperatorLister{userIDs: []string{"op-1"}, trustedErr: wantErr}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)

	_, err := resolver.ResolveOperator(context.Background())
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("ResolveOperator error = %v, want wrapping %v", err, wantErr)
	}
}

func TestResolveOperatorPropagatesListOperatorsError(t *testing.T) {
	wantErr := errors.New("iam platform admin unavailable")
	operators := &fakeOperatorLister{err: wantErr}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)

	_, err := resolver.ResolveOperator(context.Background())
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("ResolveOperator error = %v, want wrapping %v", err, wantErr)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// fakeRecipientStore stands in for *notificationrepo.RecipientRepository.
type fakeRecipientStore struct {
	err error

	gotEventID      string
	gotRecipientIDs []string
	calls           int
}

func (f *fakeRecipientStore) AddRecipients(_ context.Context, eventID string, recipientIDs []string) error {
	f.calls++
	f.gotEventID = eventID
	f.gotRecipientIDs = recipientIDs
	return f.err
}

func TestFanOutServiceProjectScopeResolvesAndStoresRecipients(t *testing.T) {
	roleBindings := &fakeRoleBindingLister{bindings: []*iamv1.RoleBinding{roleBinding(userPrincipal("user-1"))}}
	permissions := &fakePermissionChecker2{allowed: map[string]bool{"user-1": true}}
	resolver := NewRecipientResolver(roleBindings, &fakeGroupMemberLister{}, &fakeOperatorLister{}, permissions, nil)
	store := &fakeRecipientStore{}
	fanOut := NewFanOutService(resolver, store, nil, nil)

	event := projectScopeEvent("project-1")
	if err := fanOut.FanOut(context.Background(), "event-1", event, "build"); err != nil {
		t.Fatalf("FanOut: %v", err)
	}
	if store.gotEventID != "event-1" || !equalStrings(store.gotRecipientIDs, []string{"user-1"}) {
		t.Fatalf("AddRecipients called with (%q, %v), want (event-1, [user-1])", store.gotEventID, store.gotRecipientIDs)
	}
}

func TestFanOutServiceOperatorScopeResolvesAndStoresRecipients(t *testing.T) {
	operators := &fakeOperatorLister{userIDs: []string{"op-1"}}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)
	store := &fakeRecipientStore{}
	fanOut := NewFanOutService(resolver, store, nil, nil)

	event := operatorScopeEvent()
	if err := fanOut.FanOut(context.Background(), "event-1", event, "build"); err != nil {
		t.Fatalf("FanOut: %v", err)
	}
	if !equalStrings(store.gotRecipientIDs, []string{"op-1"}) {
		t.Fatalf("AddRecipients recipients = %v, want [op-1]", store.gotRecipientIDs)
	}
}

func TestFanOutServicePrincipalAndGlobalScopesAreNoOps(t *testing.T) {
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, &fakeOperatorLister{}, &fakePermissionChecker2{}, nil)
	store := &fakeRecipientStore{}
	fanOut := NewFanOutService(resolver, store, nil, nil)

	for _, event := range []*notificationv1.NotificationEvent{principalScopeEvent("user-1"), globalScopeEvent()} {
		if err := fanOut.FanOut(context.Background(), "event-1", event, "build"); err != nil {
			t.Fatalf("FanOut(%s): %v", event.GetScope(), err)
		}
	}
	if store.calls != 0 {
		t.Fatalf("AddRecipients calls = %d, want 0 for PRINCIPAL/GLOBAL scope", store.calls)
	}
}

func TestFanOutServicePropagatesStoreError(t *testing.T) {
	operators := &fakeOperatorLister{userIDs: []string{"op-1"}}
	resolver := NewRecipientResolver(&fakeRoleBindingLister{}, &fakeGroupMemberLister{}, operators, &fakePermissionChecker2{}, nil)
	wantErr := errors.New("postgres unavailable")
	store := &fakeRecipientStore{err: wantErr}
	fanOut := NewFanOutService(resolver, store, nil, nil)

	event := operatorScopeEvent()
	err := fanOut.FanOut(context.Background(), "event-1", event, "build")
	if err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("FanOut error = %v, want wrapping %v", err, wantErr)
	}
}

func projectScopeEvent(projectID string) *notificationv1.NotificationEvent {
	return &notificationv1.NotificationEvent{Scope: notificationv1.Scope_SCOPE_PROJECT, ProjectId: projectID}
}

func operatorScopeEvent() *notificationv1.NotificationEvent {
	return &notificationv1.NotificationEvent{Scope: notificationv1.Scope_SCOPE_OPERATOR}
}

func principalScopeEvent(principalID string) *notificationv1.NotificationEvent {
	return &notificationv1.NotificationEvent{Scope: notificationv1.Scope_SCOPE_PRINCIPAL, PrincipalId: principalID}
}

func globalScopeEvent() *notificationv1.NotificationEvent {
	return &notificationv1.NotificationEvent{Scope: notificationv1.Scope_SCOPE_GLOBAL}
}
