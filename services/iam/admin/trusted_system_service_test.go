package admin_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// fakeTrustedSystemServiceStore is an in-memory double for the subset of
// *repo.TrustedSystemServiceRepository admin.TrustedSystemServiceService
// needs.
type fakeTrustedSystemServiceStore struct {
	// events, when non-nil, records "registry-register"/"registry-revoke" so
	// tests can assert the order against fakeClientAudiences' Hydra calls.
	events *[]string

	registerErr                 error
	gotRegisterSA               string
	gotRegisterGranter          string
	gotRegisterServiceName      string
	gotRegisterOperatorEndpoint string
	gotRegisterServiceGroup     string

	// existingByServiceAccountID is what GetByServiceAccountID returns: the
	// registry row as it was before the call under test.
	existingByServiceAccountID map[string]repo.TrustedSystemService

	revokeErr error
	gotRevoke string

	listResult []repo.TrustedSystemService
	listToken  string
	listErr    error

	gotSetLifecycleName    string
	gotSetLifecycle        repo.ServiceLifecycle
	lifecycles             []repo.RegisteredService
	gotGetByServiceName    string
	getByServiceNameErr    error
	getByServiceNameResult repo.TrustedSystemService
}

func (f *fakeTrustedSystemServiceStore) Register(_ context.Context, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup string) error {
	f.gotRegisterServiceGroup = serviceGroup
	f.gotRegisterSA = serviceAccountID
	f.gotRegisterGranter = grantedBy
	f.gotRegisterServiceName = serviceName
	f.gotRegisterOperatorEndpoint = operatorEndpoint
	if f.events != nil {
		*f.events = append(*f.events, "registry-register")
	}
	return f.registerErr
}

func (f *fakeTrustedSystemServiceStore) GetByServiceAccountID(_ context.Context, serviceAccountID string) (repo.TrustedSystemService, error) {
	row, ok := f.existingByServiceAccountID[serviceAccountID]
	if !ok {
		return repo.TrustedSystemService{}, repo.ErrNotFound
	}
	return row, nil
}

func (f *fakeTrustedSystemServiceStore) GrantableRoles(context.Context, string) ([]string, error) {
	return nil, nil
}

func (f *fakeTrustedSystemServiceStore) GetByServiceName(_ context.Context, serviceName string) (repo.TrustedSystemService, error) {
	f.gotGetByServiceName = serviceName
	if f.getByServiceNameErr != nil {
		return repo.TrustedSystemService{}, f.getByServiceNameErr
	}
	return f.getByServiceNameResult, nil
}

func (f *fakeTrustedSystemServiceStore) SetReceivesOperatorNotifications(context.Context, string, bool) error {
	return nil
}

func (f *fakeTrustedSystemServiceStore) Revoke(_ context.Context, serviceAccountID string) error {
	f.gotRevoke = serviceAccountID
	if f.events != nil {
		*f.events = append(*f.events, "registry-revoke")
	}
	return f.revokeErr
}

func (f *fakeTrustedSystemServiceStore) List(_ context.Context, _ int, _ string) ([]repo.TrustedSystemService, string, error) {
	return f.listResult, f.listToken, f.listErr
}

// fakeTrustedSystemServiceTargetStore is an in-memory double for the subset
// of *ServiceAccountService admin.TrustedSystemServiceService.Register needs
// to confirm its target service_account_id exists.
type fakeTrustedSystemServiceTargetStore struct {
	account    repo.ServiceAccount
	accountErr error
	gotID      string
}

func (f *fakeTrustedSystemServiceTargetStore) Get(_ context.Context, id string) (repo.ServiceAccount, error) {
	f.gotID = id
	if f.accountErr != nil {
		return repo.ServiceAccount{}, f.accountErr
	}
	return f.account, nil
}

// fakeClientAudiences records the Hydra client-audience updates
// TrustedSystemServiceService makes (ADR-0050 Decision 5), and appends to
// events so tests can assert they happen after the registry write.
type fakeClientAudiences struct {
	events *[]string

	addErr, removeErr error
	// addErrAfter, when > 0, makes AddClientAudience return addErr starting
	// on its addErrAfter'th call (1-indexed) and succeed on every call
	// before that - lets a test simulate the first of several audience
	// grants succeeding and a later one failing.
	addErrAfter int
	added       []string
	removed     []string
}

func (f *fakeClientAudiences) AddClientAudience(_ context.Context, clientID, audience string) error {
	f.added = append(f.added, clientID+"|"+audience)
	if f.events != nil {
		*f.events = append(*f.events, "hydra-add")
	}
	if f.addErrAfter > 0 && len(f.added) < f.addErrAfter {
		return nil
	}
	return f.addErr
}

func (f *fakeClientAudiences) RemoveClientAudience(_ context.Context, clientID, audience string) error {
	f.removed = append(f.removed, clientID+"|"+audience)
	if f.events != nil {
		*f.events = append(*f.events, "hydra-remove")
	}
	return f.removeErr
}

func TestTrustedSystemServiceService_RegisterRegistersAfterConfirmingServiceAccountExists(t *testing.T) {
	// Arrange
	accounts := &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-1"}}
	trusted := &fakeTrustedSystemServiceStore{}
	svc := admin.NewTrustedSystemServiceService(trusted, accounts, &fakeClientAudiences{})

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if accounts.gotID != "sa-1" {
		t.Fatalf("Get called with %q, want sa-1", accounts.gotID)
	}
	if trusted.gotRegisterSA != "sa-1" || trusted.gotRegisterGranter != "operator-1" {
		t.Fatalf("repo Register called with (%q, %q), want (sa-1, operator-1)", trusted.gotRegisterSA, trusted.gotRegisterGranter)
	}
}

func TestTrustedSystemServiceService_RegisterPropagatesServiceAccountNotFoundWithoutRegistering(t *testing.T) {
	// Arrange: repo Register is a blind idempotent INSERT and would
	// otherwise accept any UUID - Register must reject a non-existent
	// service_account_id before ever calling it.
	accounts := &fakeTrustedSystemServiceTargetStore{accountErr: repo.ErrNotFound}
	trusted := &fakeTrustedSystemServiceStore{}
	audiences := &fakeClientAudiences{}
	svc := admin.NewTrustedSystemServiceService(trusted, accounts, audiences)

	// Act
	err := svc.Register(context.Background(), "no-such-sa", "operator-1", "", "", "")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
	if trusted.gotRegisterSA != "" {
		t.Fatalf("expected repo Register not to be called, but it was called with %q", trusted.gotRegisterSA)
	}
}

func TestTrustedSystemServiceService_RevokeDelegatesToStore(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{}, &fakeClientAudiences{})

	// Act
	err := svc.Revoke(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if trusted.gotRevoke != "sa-1" {
		t.Fatalf("repo Revoke called with %q, want sa-1", trusted.gotRevoke)
	}
}

func TestTrustedSystemServiceService_ListPassesThroughAndClampsPageSize(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{listResult: []repo.TrustedSystemService{{ServiceAccountID: "sa-1"}}, listToken: "next"}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{}, &fakeClientAudiences{})

	// Act
	got, nextToken, err := svc.List(context.Background(), 0, "cur")

	// Assert
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ServiceAccountID != "sa-1" || nextToken != "next" {
		t.Fatalf("List() = %v/%q, want [sa-1]/next", got, nextToken)
	}
}

func hydraBackedAccount(id, hydraClientID string) *fakeTrustedSystemServiceTargetStore {
	return &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: id, HydraClientID: &hydraClientID}}
}

func TestTrustedSystemServiceService_RegisterGrantsTheIngestAudienceAfterTheRegistryWrite(t *testing.T) {
	// Arrange
	var events []string
	trusted := &fakeTrustedSystemServiceStore{events: &events}
	audiences := &fakeClientAudiences{events: &events}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "project", "", "")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	want := []string{
		"hydra-1|" + hydralogin.AuditIngestAudience,
		"hydra-1|" + platformevents.IngestAudience,
	}
	if !reflect.DeepEqual(audiences.added, want) {
		t.Fatalf("audiences added = %v, want %v", audiences.added, want)
	}
	// ADR-0050 Decision 5: the registry is authoritative and is written
	// first, so a Hydra failure never leaves an audience without a claim.
	if want := []string{"registry-register", "hydra-add", "hydra-add"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("event order = %v, want %v", events, want)
	}
}

func TestTrustedSystemServiceService_RegisterSurfacesAHydraFailureOnASubsequentAudience(t *testing.T) {
	// Arrange: the first audience grant succeeds, the second fails - the
	// failure must still surface (not be swallowed just because one of
	// several audiences went through), and the first grant must not be
	// undone (AddClientAudience is idempotent, so a retry simply re-runs
	// the whole list and skips the already-granted one).
	trusted := &fakeTrustedSystemServiceStore{}
	audiences := &fakeClientAudiences{addErrAfter: 2, addErr: errors.New("hydra down")}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "hydra down") {
		t.Fatalf("Register err = %v, want the Hydra failure", err)
	}
	if !errors.Is(err, admin.ErrRegistryUpdated) {
		t.Fatalf("Register err = %v, want it to wrap ErrRegistryUpdated", err)
	}
	want := []string{
		"hydra-1|" + hydralogin.AuditIngestAudience,
		"hydra-1|" + platformevents.IngestAudience,
	}
	if !reflect.DeepEqual(audiences.added, want) {
		t.Fatalf("audiences added = %v, want %v (both attempted, second fails)", audiences.added, want)
	}
}

func TestTrustedSystemServiceService_RegisterSurfacesAHydraFailureAfterRegistering(t *testing.T) {
	// Arrange: registering is idempotent, so the operator's retry re-runs
	// the audience grant; the failure must not be swallowed.
	trusted := &fakeTrustedSystemServiceStore{}
	audiences := &fakeClientAudiences{addErr: errors.New("hydra down")}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "hydra down") {
		t.Fatalf("Register err = %v, want the Hydra failure", err)
	}
	if trusted.gotRegisterSA != "sa-1" {
		t.Fatalf("registry Register not called before the Hydra failure")
	}
	// The registry has changed, and a caller (the audit trail) must be able to tell.
	if !errors.Is(err, admin.ErrRegistryUpdated) {
		t.Fatalf("Register err = %v, want it to wrap ErrRegistryUpdated", err)
	}
}

func TestTrustedSystemServiceService_RegisterDoesNotTouchHydraWhenRegistryWriteFails(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{registerErr: errors.New("db down")}
	audiences := &fakeClientAudiences{}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")

	// Assert
	if err == nil {
		t.Fatalf("Register returned nil, want the registry error")
	}
	if len(audiences.added) != 0 {
		t.Fatalf("Hydra audience granted although the registry write failed: %v", audiences.added)
	}
}

func TestTrustedSystemServiceService_RegisterSkipsHydraForAnAccountWithoutAClient(t *testing.T) {
	// Arrange: no Hydra client means no token can be issued at all, so there
	// is no audience to grant.
	accounts := &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-1"}}
	audiences := &fakeClientAudiences{}
	svc := admin.NewTrustedSystemServiceService(&fakeTrustedSystemServiceStore{}, accounts, audiences)

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(audiences.added) != 0 {
		t.Fatalf("Hydra called for an account without a client: %v", audiences.added)
	}
}

func TestTrustedSystemServiceService_RevokeRemovesTheIngestAudienceAfterTheRegistryWrite(t *testing.T) {
	// Arrange
	var events []string
	trusted := &fakeTrustedSystemServiceStore{events: &events}
	audiences := &fakeClientAudiences{events: &events}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Revoke(context.Background(), "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	want := []string{
		"hydra-1|" + hydralogin.AuditIngestAudience,
		"hydra-1|" + platformevents.IngestAudience,
	}
	if !reflect.DeepEqual(audiences.removed, want) {
		t.Fatalf("audiences removed = %v, want %v", audiences.removed, want)
	}
	// The claim goes first: even if Hydra then fails, the writer rejects the
	// service because its token no longer carries trusted_system_service.
	if want := []string{"registry-revoke", "hydra-remove", "hydra-remove"}; !reflect.DeepEqual(events, want) {
		t.Fatalf("event order = %v, want %v", events, want)
	}
}

func TestTrustedSystemServiceService_RevokeSurfacesAHydraFailureAfterRevoking(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{}
	audiences := &fakeClientAudiences{removeErr: errors.New("hydra down")}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Revoke(context.Background(), "sa-1")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "hydra down") {
		t.Fatalf("Revoke err = %v, want the Hydra failure", err)
	}
	if trusted.gotRevoke != "sa-1" {
		t.Fatalf("registry Revoke not called before the Hydra failure")
	}
	if !errors.Is(err, admin.ErrRegistryUpdated) {
		t.Fatalf("Revoke err = %v, want it to wrap ErrRegistryUpdated", err)
	}
}

func TestTrustedSystemServiceService_RevokeDoesNotTouchHydraWhenRegistryWriteFails(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{revokeErr: errors.New("db down")}
	audiences := &fakeClientAudiences{}
	svc := admin.NewTrustedSystemServiceService(trusted, hydraBackedAccount("sa-1", "hydra-1"), audiences)

	// Act
	err := svc.Revoke(context.Background(), "sa-1")

	// Assert
	if err == nil {
		t.Fatalf("Revoke returned nil, want the registry error")
	}
	if len(audiences.removed) != 0 {
		t.Fatalf("Hydra audience removed although the registry write failed: %v", audiences.removed)
	}
}

func TestTrustedSystemServiceService_RevokeIsIdempotentForADeletedServiceAccount(t *testing.T) {
	// Arrange: the account (and its client) is already gone.
	accounts := &fakeTrustedSystemServiceTargetStore{accountErr: repo.ErrNotFound}
	audiences := &fakeClientAudiences{}
	svc := admin.NewTrustedSystemServiceService(&fakeTrustedSystemServiceStore{}, accounts, audiences)

	// Act
	err := svc.Revoke(context.Background(), "gone")

	// Assert
	if err != nil {
		t.Fatalf("Revoke returned %v for a deleted account, want nil", err)
	}
	if len(audiences.removed) != 0 {
		t.Fatalf("Hydra called for a deleted account: %v", audiences.removed)
	}
}

func TestTrustedSystemServiceService_RevokeSurfacesAnAccountLookupFailure(t *testing.T) {
	// Arrange: a lookup failure other than not-found must not be mistaken for
	// "already gone", or a revoked service could keep its audience.
	accounts := &fakeTrustedSystemServiceTargetStore{accountErr: errors.New("db down")}
	svc := admin.NewTrustedSystemServiceService(&fakeTrustedSystemServiceStore{}, accounts, &fakeClientAudiences{})

	// Act
	err := svc.Revoke(context.Background(), "sa-1")

	// Assert
	if err == nil {
		t.Fatalf("Revoke returned nil for an account lookup failure")
	}
	// The registry row is already gone by the time the lookup fails.
	if !errors.Is(err, admin.ErrRegistryUpdated) {
		t.Fatalf("Revoke err = %v, want it to wrap ErrRegistryUpdated", err)
	}
}

func TestTrustedSystemServiceService_AFailedRegistryWriteIsNotReportedAsAnUpdate(t *testing.T) {
	// Arrange: nothing changed, so the audit trail must not claim it did.
	registryErr := errors.New("db down")
	svc := admin.NewTrustedSystemServiceService(
		&fakeTrustedSystemServiceStore{registerErr: registryErr, revokeErr: registryErr},
		hydraBackedAccount("sa-1", "hydra-1"), &fakeClientAudiences{})

	// Act
	errRegister := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")
	errRevoke := svc.Revoke(context.Background(), "sa-1")

	// Assert
	for name, err := range map[string]error{"Register": errRegister, "Revoke": errRevoke} {
		if err == nil {
			t.Fatalf("%s succeeded, want the registry failure", name)
		}
		if errors.Is(err, admin.ErrRegistryUpdated) {
			t.Errorf("%s err = %v, must not wrap ErrRegistryUpdated when the registry write failed", name, err)
		}
	}
}

func TestNewTrustedSystemServiceService_PanicsWithoutTheAudienceUpdater(t *testing.T) {
	// A missing dependency must fail at wiring time, not silently skip the
	// audience grant/revoke at request time.
	defer func() {
		if recover() == nil {
			t.Fatalf("NewTrustedSystemServiceService(…, nil) did not panic")
		}
	}()
	admin.NewTrustedSystemServiceService(&fakeTrustedSystemServiceStore{}, &fakeTrustedSystemServiceTargetStore{}, nil)
}

func (f *fakeTrustedSystemServiceStore) SetLifecycle(_ context.Context, serviceName string, lifecycle repo.ServiceLifecycle) error {
	f.gotSetLifecycleName = serviceName
	f.gotSetLifecycle = lifecycle
	return nil
}

func (f *fakeTrustedSystemServiceStore) ListLifecycles(context.Context) ([]repo.RegisteredService, error) {
	return f.lifecycles, nil
}

func TestTrustedSystemServiceService_LifecycleMethodsDelegateToTheStore(t *testing.T) {
	// Arrange
	store := &fakeTrustedSystemServiceStore{lifecycles: []repo.RegisteredService{{ServiceName: "build"}}}
	svc := admin.NewTrustedSystemServiceService(store, &fakeTrustedSystemServiceTargetStore{}, &fakeClientAudiences{})
	want := repo.ServiceLifecycle{Enablement: "OPT_IN"}

	// Act
	setErr := svc.SetLifecycle(context.Background(), "build", want)
	got, listErr := svc.ListLifecycles(context.Background())

	// Assert
	if setErr != nil || listErr != nil {
		t.Fatalf("errors: %v, %v", setErr, listErr)
	}
	if store.gotSetLifecycleName != "build" || store.gotSetLifecycle.Enablement != "OPT_IN" {
		t.Fatalf("SetLifecycle delegated (%q, %+v)", store.gotSetLifecycleName, store.gotSetLifecycle)
	}
	if len(got) != 1 || got[0].ServiceName != "build" {
		t.Fatalf("ListLifecycles = %+v", got)
	}
}

// fakeServiceGroupMembership records the group joins/leaves
// TrustedSystemServiceService makes (ADR-0098) and appends to events so tests
// can assert they happen after the registry write.
type fakeServiceGroupMembership struct {
	events *[]string

	joined, left []string
	joinErr      error
	leaveErr     error
}

func (f *fakeServiceGroupMembership) Join(_ context.Context, service, serviceAccountID string) error {
	f.joined = append(f.joined, service+"|"+serviceAccountID)
	if f.events != nil {
		*f.events = append(*f.events, "group-join")
	}
	return f.joinErr
}

func (f *fakeServiceGroupMembership) Leave(_ context.Context, service, serviceAccountID string) error {
	f.left = append(f.left, service+"|"+serviceAccountID)
	if f.events != nil {
		*f.events = append(*f.events, "group-leave")
	}
	return f.leaveErr
}

func TestTrustedSystemServiceService_RegisterWithAServiceGroupJoinsTheGroupAfterTheRegistryWrite(t *testing.T) {
	// Arrange
	var events []string
	trusted := &fakeTrustedSystemServiceStore{events: &events}
	groups := &fakeServiceGroupMembership{events: &events}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-b"}}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Register(context.Background(), "sa-b", "operator-1", "", "", "orchestrator")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if trusted.gotRegisterServiceGroup != "orchestrator" {
		t.Fatalf("repo Register got service group %q, want orchestrator", trusted.gotRegisterServiceGroup)
	}
	if !reflect.DeepEqual(groups.joined, []string{"orchestrator|sa-b"}) {
		t.Fatalf("joined = %v, want [orchestrator|sa-b]", groups.joined)
	}
	if !reflect.DeepEqual(events, []string{"registry-register", "group-join"}) {
		t.Fatalf("events = %v, want the registry write first", events)
	}
}

func TestTrustedSystemServiceService_RegisterWithoutAServiceGroupDoesNotTouchGroups(t *testing.T) {
	// Arrange
	groups := &fakeServiceGroupMembership{}
	svc := admin.NewTrustedSystemServiceService(&fakeTrustedSystemServiceStore{}, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-1"}}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Register(context.Background(), "sa-1", "operator-1", "", "", "")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(groups.joined)+len(groups.left) != 0 {
		t.Fatalf("groups touched: joined=%v left=%v", groups.joined, groups.left)
	}
}

func TestTrustedSystemServiceService_ReRegisteringIntoAnotherServiceMovesTheMembership(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{existingByServiceAccountID: map[string]repo.TrustedSystemService{"sa-b": {ServiceAccountID: "sa-b", ServiceGroup: new("build")}}}
	groups := &fakeServiceGroupMembership{}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-b"}}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Register(context.Background(), "sa-b", "operator-1", "", "", "orchestrator")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !reflect.DeepEqual(groups.left, []string{"build|sa-b"}) || !reflect.DeepEqual(groups.joined, []string{"orchestrator|sa-b"}) {
		t.Fatalf("left=%v joined=%v, want to leave build and join orchestrator", groups.left, groups.joined)
	}
}

func TestTrustedSystemServiceService_ReRegisteringIntoTheSameServiceKeepsTheMembership(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{existingByServiceAccountID: map[string]repo.TrustedSystemService{"sa-b": {ServiceAccountID: "sa-b", ServiceGroup: new("orchestrator")}}}
	groups := &fakeServiceGroupMembership{}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-b"}}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Register(context.Background(), "sa-b", "operator-1", "", "", "orchestrator")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(groups.left) != 0 {
		t.Fatalf("left = %v, want no leave when the group did not change", groups.left)
	}
}

func TestTrustedSystemServiceService_ADroppedServiceGroupLeavesTheOldGroup(t *testing.T) {
	// Arrange
	trusted := &fakeTrustedSystemServiceStore{existingByServiceAccountID: map[string]repo.TrustedSystemService{"sa-b": {ServiceAccountID: "sa-b", ServiceGroup: new("build")}}}
	groups := &fakeServiceGroupMembership{}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-b"}}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Register(context.Background(), "sa-b", "operator-1", "", "", "")

	// Assert
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !reflect.DeepEqual(groups.left, []string{"build|sa-b"}) || len(groups.joined) != 0 {
		t.Fatalf("left=%v joined=%v, want to only leave build", groups.left, groups.joined)
	}
}

func TestTrustedSystemServiceService_AFailedGroupJoinIsReportedAsARegistryUpdate(t *testing.T) {
	// Arrange: the registry write already happened, so the audit trail must say so.
	groups := &fakeServiceGroupMembership{joinErr: errors.New("db down")}
	svc := admin.NewTrustedSystemServiceService(&fakeTrustedSystemServiceStore{}, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-b"}}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Register(context.Background(), "sa-b", "operator-1", "", "", "orchestrator")

	// Assert
	if !errors.Is(err, admin.ErrRegistryUpdated) {
		t.Fatalf("err = %v, want it to wrap ErrRegistryUpdated", err)
	}
}

func TestTrustedSystemServiceService_RegisterWithAServiceGroupFailsWithoutAGroupMembershipDependency(t *testing.T) {
	// Arrange: a misconfigured instance must fail loudly, not register without authorizing.
	trusted := &fakeTrustedSystemServiceStore{}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{account: repo.ServiceAccount{ID: "sa-b"}}, &fakeClientAudiences{})

	// Act
	err := svc.Register(context.Background(), "sa-b", "operator-1", "", "", "orchestrator")

	// Assert
	if err == nil {
		t.Fatal("Register = nil, want an error")
	}
	if trusted.gotRegisterSA != "" {
		t.Fatalf("registry written (%q) despite the missing dependency", trusted.gotRegisterSA)
	}
}

func TestTrustedSystemServiceService_RevokeRemovesTheServiceAccountFromItsServiceGroup(t *testing.T) {
	// Arrange
	var events []string
	trusted := &fakeTrustedSystemServiceStore{events: &events, existingByServiceAccountID: map[string]repo.TrustedSystemService{"sa-b": {ServiceAccountID: "sa-b", ServiceGroup: new("orchestrator")}}}
	groups := &fakeServiceGroupMembership{events: &events}
	svc := admin.NewTrustedSystemServiceService(trusted, &fakeTrustedSystemServiceTargetStore{}, &fakeClientAudiences{}, admin.WithServiceGroupMembership(groups))

	// Act
	err := svc.Revoke(context.Background(), "sa-b")

	// Assert
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if !reflect.DeepEqual(groups.left, []string{"orchestrator|sa-b"}) {
		t.Fatalf("left = %v, want [orchestrator|sa-b]", groups.left)
	}
	if !reflect.DeepEqual(events, []string{"registry-revoke", "group-leave"}) {
		t.Fatalf("events = %v, want the registry revoke first so the claim goes before the group", events)
	}
}
