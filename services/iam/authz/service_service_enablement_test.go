package authz_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// ADR-0100: permissions of an OPT_IN service the Project has not enabled are
// dropped from the effective set, and a denial says why - but only to a
// principal that would otherwise have been allowed.

const (
	keyBucketsWrite = "storage.buckets.create"
	keyBucketsRead  = "storage.buckets.read"
	keyProjectRead  = "project.projects.read"
	keyConfigRead   = "config.config.read"
)

var mallory = rbac.Principal{Type: rbac.PrincipalUser, ID: "mallory"}

// fakeEnabledServices is an in-memory double for
// repo.ProjectServiceEnablementRepository.
type fakeEnabledServices struct {
	byProject map[string][]string
	err       error
	calls     int
}

func (f *fakeEnabledServices) GetEnabled(_ context.Context, projectID string) ([]string, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.byProject[projectID], nil
}

// fakeOptInServices is an in-memory double for the registry's OPT_IN services.
type fakeOptInServices struct {
	services []string
	err      error
	calls    int
}

func (f *fakeOptInServices) OptInServices(_ context.Context) ([]string, error) {
	f.calls++
	return f.services, f.err
}

// enablementTestService grants alice every permission in project-a through one
// role (mallory has no binding), so any denial of alice comes from the
// enablement mask. storage and config are OPT_IN; project is ALWAYS_ON.
func enablementTestService(enabled *fakeEnabledServices, optIn *fakeOptInServices, cache *fakeCache) *authz.Service {
	opts := []authz.Option{authz.WithServiceEnablements(enabled, optIn)}
	if cache != nil {
		opts = append(opts, authz.WithEffectivePermissionsCache(cache))
	}
	return authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-all"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-all": {ID: "role-all", Permissions: rbac.NewPermissionSet().WithBit(0).WithBit(1).WithBit(2).WithBit(3)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{Service: "storage", PermissionKey: keyBucketsRead, BitIndex: 0, Tier: rbac.TierReader},
			{Service: "storage", PermissionKey: keyBucketsWrite, BitIndex: 1, Tier: rbac.TierWriter},
			{Service: "project", PermissionKey: keyProjectRead, BitIndex: 2, Tier: rbac.TierReader},
			{Service: "config", PermissionKey: keyConfigRead, BitIndex: 3, Tier: rbac.TierReader},
		}},
		opts...,
	)
}

func optInStorageAndConfig() *fakeOptInServices {
	return &fakeOptInServices{services: []string{"storage", "config"}}
}

func TestService_ServiceEnablement_deniesAnUnenabledOptInServiceWithAReason(t *testing.T) {
	// Arrange: storage is OPT_IN and project-a has enabled nothing.
	svc := enablementTestService(&fakeEnabledServices{}, optInStorageAndConfig(), nil)

	// Act
	got, err := svc.CheckPermissionDecision(context.Background(), projectA, alice, keyBucketsWrite)

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionDecision: %v", err)
	}
	if got.Allowed {
		t.Fatal("alice was allowed a permission of a service project-a has not enabled")
	}
	if got.Reason != authz.DenyReasonServiceNotEnabled {
		t.Errorf("Reason = %v, want DenyReasonServiceNotEnabled", got.Reason)
	}
	if got.ServiceID != "storage" {
		t.Errorf("ServiceID = %q, want the registering service %q", got.ServiceID, "storage")
	}
}

func TestService_ServiceEnablement_allowsAnEnabledOptInServiceAndEveryAlwaysOnPermission(t *testing.T) {
	// Arrange: project-a enabled storage only; project is ALWAYS_ON.
	enabled := &fakeEnabledServices{byProject: map[string][]string{projectA: {"storage"}}}
	svc := enablementTestService(enabled, optInStorageAndConfig(), nil)

	// Act
	got, err := svc.CheckPermissions(context.Background(), projectA, alice, []string{keyBucketsWrite, keyBucketsRead, keyProjectRead, keyConfigRead})

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}
	want := map[string]bool{keyBucketsWrite: true, keyBucketsRead: true, keyProjectRead: true, keyConfigRead: false}
	for key, w := range want {
		if got[key] != w {
			t.Errorf("%s = %v, want %v", key, got[key], w)
		}
	}
}

func TestService_ServiceEnablement_doesNotRevealUnenabledServicesToAPrincipalWithoutThePermission(t *testing.T) {
	// Arrange: mallory holds nothing, and storage is not enabled.
	svc := enablementTestService(&fakeEnabledServices{}, optInStorageAndConfig(), nil)

	// Act
	got, err := svc.CheckPermissionDecision(context.Background(), projectA, mallory, keyBucketsWrite)

	// Assert: she must see a plain permission denial, not "service not enabled".
	if err != nil {
		t.Fatalf("CheckPermissionDecision: %v", err)
	}
	if got.Allowed {
		t.Fatal("mallory was allowed a permission she does not hold")
	}
	if got.Reason != authz.DenyReasonPermissionDenied {
		t.Errorf("Reason = %v, want DenyReasonPermissionDenied (no leak of the project's enabled services)", got.Reason)
	}
}

func TestService_ServiceEnablement_reportsPermissionDeniedForAnEnabledServiceTheCallerLacks(t *testing.T) {
	// Arrange: storage is enabled but mallory holds no permission.
	enabled := &fakeEnabledServices{byProject: map[string][]string{projectA: {"storage"}}}
	svc := enablementTestService(enabled, optInStorageAndConfig(), nil)

	// Act
	got, err := svc.CheckPermissionDecision(context.Background(), projectA, mallory, keyBucketsWrite)

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionDecision: %v", err)
	}
	if got.Allowed || got.Reason != authz.DenyReasonPermissionDenied {
		t.Errorf("got %+v, want denied with DenyReasonPermissionDenied", got)
	}
}

func TestService_ServiceEnablement_allowedDecisionCarriesNoReason(t *testing.T) {
	// Arrange
	enabled := &fakeEnabledServices{byProject: map[string][]string{projectA: {"storage"}}}
	svc := enablementTestService(enabled, optInStorageAndConfig(), nil)

	// Act
	got, err := svc.CheckPermissionDecision(context.Background(), projectA, alice, keyBucketsWrite)

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionDecision: %v", err)
	}
	if !got.Allowed || got.Reason != authz.DenyReasonNone {
		t.Errorf("got %+v, want allowed with DenyReasonNone", got)
	}
}

func TestService_ServiceEnablement_dropsUnenabledPermissionsFromListEffectivePermissions(t *testing.T) {
	// Arrange
	svc := enablementTestService(&fakeEnabledServices{}, optInStorageAndConfig(), nil)

	// Act
	keys, disabled, err := svc.ListEffectivePermissions(context.Background(), projectA, alice)

	// Assert: only the ALWAYS_ON project permission is usable, and the rest
	// that is held is reported apart.
	if err != nil {
		t.Fatalf("ListEffectivePermissions: %v", err)
	}
	if len(keys) != 1 || keys[0] != keyProjectRead {
		t.Errorf("ListEffectivePermissions = %v, want [%s]", keys, keyProjectRead)
	}
	if !slices.Contains(disabled, keyBucketsRead) || slices.Contains(disabled, keyProjectRead) {
		t.Errorf("service disabled keys = %v, want the held keys of services not enabled", disabled)
	}
}

func TestService_ServiceEnablement_appliesToCheckPermissionForPrincipals(t *testing.T) {
	// Arrange
	svc := enablementTestService(&fakeEnabledServices{}, optInStorageAndConfig(), newFakeCache())

	// Act
	got, err := svc.CheckPermissionForPrincipals(context.Background(), projectA, []rbac.Principal{alice}, keyBucketsRead)

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	if got[alice.ID] {
		t.Error("a permission of an unenabled service was granted through CheckPermissionForPrincipals")
	}
}

func TestService_ServiceEnablement_aServiceThatIsNotOptInIsNeverMasked(t *testing.T) {
	// Arrange: the registry lists no OPT_IN service (ALWAYS_ON or unregistered).
	svc := enablementTestService(&fakeEnabledServices{}, &fakeOptInServices{}, nil)

	// Act
	got, err := svc.CheckPermission(context.Background(), projectA, alice, keyBucketsWrite)

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !got {
		t.Error("a permission of a service that is not OPT_IN was masked")
	}
}

func TestService_ServiceEnablement_withoutTheOptionNothingIsMasked(t *testing.T) {
	// Arrange
	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-all"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{"role-all": {ID: "role-all", Permissions: rbac.NewPermissionSet().WithBit(0)}}},
		&fakePermissions{entries: []rbac.CatalogEntry{{Service: "storage", PermissionKey: keyBucketsRead, BitIndex: 0, Tier: rbac.TierReader}}},
	)

	// Act
	got, err := svc.CheckPermission(context.Background(), projectA, alice, keyBucketsRead)

	// Assert
	if err != nil || !got {
		t.Errorf("got (%v, %v), want (true, nil): no enablement source means no mask", got, err)
	}
}

func TestService_ServiceEnablement_cachesBothHalvesSoTheReasonSurvivesAnL2Hit(t *testing.T) {
	// Arrange
	cache := newFakeCache()
	svc := enablementTestService(&fakeEnabledServices{}, optInStorageAndConfig(), cache)
	ctx := context.Background()

	// Act: the first call fills L2 from L3 ...
	if _, err := svc.CheckPermissionDecision(ctx, projectA, alice, keyBucketsWrite); err != nil {
		t.Fatalf("first CheckPermissionDecision: %v", err)
	}
	key := fakeCacheKey(projectA, alice)
	cache.store[key] = cache.sets[key]
	cache.disabledStore[key] = cache.disabledSets[key]
	// ... and the second is served from L2 alone.
	got, err := svc.CheckPermissionDecision(ctx, projectA, alice, keyBucketsWrite)

	// Assert
	if err != nil {
		t.Fatalf("second CheckPermissionDecision: %v", err)
	}
	if got.Allowed || got.Reason != authz.DenyReasonServiceNotEnabled {
		t.Errorf("L2 hit gave %+v, want denied with DenyReasonServiceNotEnabled", got)
	}
	if cache.sets[key].HasBit(1) {
		t.Error("the unenabled permission was cached as granted")
	}
	if !cache.disabledSets[key].HasBit(1) {
		t.Error("the held-but-masked permission was not cached in ServiceDisabled")
	}
}

func TestService_ServiceEnablement_consultsTheSourcesOnlyOnACacheMiss(t *testing.T) {
	// Arrange: an L2 hit must not touch the enablement mirror at all.
	cache := newFakeCache()
	enabled := &fakeEnabledServices{}
	optIn := optInStorageAndConfig()
	svc := enablementTestService(enabled, optIn, cache)
	key := fakeCacheKey(projectA, alice)
	cache.store[key] = rbac.NewPermissionSet().WithBit(2)
	cache.disabledStore[key] = rbac.NewPermissionSet().WithBit(0).WithBit(1).WithBit(3)

	// Act
	if _, err := svc.CheckPermissionDecision(context.Background(), projectA, alice, keyProjectRead); err != nil {
		t.Fatalf("CheckPermissionDecision: %v", err)
	}

	// Assert
	if enabled.calls != 0 || optIn.calls != 0 {
		t.Errorf("sources consulted on an L2 hit: enabled=%d optIn=%d", enabled.calls, optIn.calls)
	}
}

func TestService_ServiceEnablement_failsClosedWhenTheEnabledServicesCannotBeRead(t *testing.T) {
	// Arrange
	svc := enablementTestService(&fakeEnabledServices{err: errors.New("db down")}, optInStorageAndConfig(), nil)

	// Act
	_, err := svc.CheckPermission(context.Background(), projectA, alice, keyProjectRead)

	// Assert
	if err == nil {
		t.Fatal("CheckPermission succeeded although the enabled services could not be read")
	}
}

func TestService_ServiceEnablement_failsClosedWhenTheOptInServicesCannotBeRead(t *testing.T) {
	// Arrange
	svc := enablementTestService(&fakeEnabledServices{}, &fakeOptInServices{err: errors.New("db down")}, nil)

	// Act
	_, err := svc.CheckPermission(context.Background(), projectA, alice, keyProjectRead)

	// Assert
	if err == nil {
		t.Fatal("CheckPermission succeeded although the OPT_IN services could not be read")
	}
}
