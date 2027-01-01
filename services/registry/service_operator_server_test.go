package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

var (
	operatorHeaders = map[string]string{
		forwardauth.HeaderPrincipalType:     "user",
		forwardauth.HeaderPrincipalID:       "operator-1",
		forwardauth.HeaderPrincipalOperator: "true",
	}
	trustedSystemServiceHeaders = map[string]string{
		forwardauth.HeaderPrincipalType:                 "service_account",
		forwardauth.HeaderPrincipalID:                   "iam-sa",
		forwardauth.HeaderPrincipalTrustedSystemService: "true",
	}
	plainUserHeaders = map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}
)

func describeCatalogAs(headers map[string]string) *serviceoperatorv1.DescribeCatalogRequest {
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func enabledAs(projectID string, headers map[string]string) *serviceoperatorv1.OnProjectServiceEnabledRequest {
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: projectID}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestServiceOperatorServerDescribeCatalogReturnsPermissionsRolesAndLifecycle(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakePurger{}, &fakeProjectAgentGranter{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	if got := len(resp.GetPermissions()); got != len(PermissionSpecs) {
		t.Fatalf("permissions = %d, want %d", got, len(PermissionSpecs))
	}
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	if tiers[PermissionRepositoriesRead] != serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER ||
		tiers[PermissionRepositoriesWrite] != serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER ||
		tiers[PermissionRepositoriesDelete] != serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER {
		t.Fatalf("tiers = %v", tiers)
	}
	roles := resp.GetPredefinedRoles()
	if len(roles) != 3 ||
		roles[0].GetName() != PublisherRoleName || len(roles[0].GetPermissionKeys()) != 2 || roles[0].GetPermissionKeys()[0] != PermissionRepositoriesRead || roles[0].GetPermissionKeys()[1] != PermissionRepositoriesWrite ||
		roles[1].GetName() != TagCleanerRoleName || len(roles[1].GetPermissionKeys()) != 1 || roles[1].GetPermissionKeys()[0] != PermissionRepositoriesDelete ||
		roles[2].GetName() != PullerRoleName || len(roles[2].GetPermissionKeys()) != 1 || roles[2].GetPermissionKeys()[0] != PermissionRepositoriesRead {
		t.Fatalf("predefined roles = %v", roles)
	}
	life := resp.GetLifecycle()
	if life.GetDescription() == "" {
		t.Error("the service must declare the description the Services page shows")
	}
	if life.GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN || len(life.GetDependsOn()) != 0 {
		t.Fatalf("lifecycle = %v, want OPT_IN with no depends_on (ADR-0076)", life)
	}
	if !life.GetHandlesProjectDeletion() {
		t.Fatalf("lifecycle = %v, want handles_project_deletion now that OnProjectDeleted purges repositories (ADR-0075)", life)
	}
}

func TestServiceOperatorServerDescribeCatalogAllowsOperatorAndDeniesOthers(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code // 0 = allowed
	}{
		{"operator", operatorHeaders, 0},
		{"trusted system service", trustedSystemServiceHeaders, 0},
		{"plain user", plainUserHeaders, connect.CodePermissionDenied},
		{"no principal", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			server := NewServiceOperatorServer(&fakePurger{}, &fakeProjectAgentGranter{})

			// Act
			_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(tt.headers)))

			// Assert
			if tt.want == 0 {
				if err != nil {
					t.Fatalf("err = %v, want allowed", err)
				}
				return
			}
			var ce *connect.Error
			if !errors.As(err, &ce) || ce.Code() != tt.want {
				t.Fatalf("err = %v, want code %v", err, tt.want)
			}
		})
	}
}

type fakeProjectAgentGranter struct {
	err      error
	gotRoles []string
	gotIDs   []string

	// Service group grants (ADR-0151: the cache sync service accounts).
	groupErr   error
	groupRoles []string
	groupIDs   []string
}

func (f *fakeProjectAgentGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.groupRoles = append(f.groupRoles, in.GetRoleName())
	f.groupIDs = append(f.groupIDs, in.GetProjectId())
	if f.groupErr != nil {
		return nil, f.groupErr
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb-group"}, nil
}

func (f *fakeProjectAgentGranter) GrantRoleToProjectAgent(_ context.Context, in *iamv1.GrantRoleToProjectAgentRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.gotRoles = append(f.gotRoles, in.GetRoleName())
	f.gotIDs = append(f.gotIDs, in.GetProjectId())
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb"}, nil
}

func TestServiceOperatorServerOnProjectServiceEnabledGrantsThePullerRoleToTheProjectsAgent(t *testing.T) {
	// Arrange
	granter := &fakeProjectAgentGranter{}
	server := NewServiceOperatorServer(&fakePurger{}, granter)

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(testProjectID, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectServiceEnabled: %v", err)
	}
	if len(granter.gotRoles) != 1 || granter.gotRoles[0] != PullerRoleName || granter.gotIDs[0] != testProjectID {
		t.Fatalf("granted %v on %v, want %s on %s", granter.gotRoles, granter.gotIDs, PullerRoleName, testProjectID)
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledGrantsThePullerRoleToTheServiceGroup(t *testing.T) {
	// Arrange: the registry-controllers group holds the cache sync service accounts (ADR-0151)
	granter := &fakeProjectAgentGranter{}
	server := NewServiceOperatorServer(&fakePurger{}, granter)

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(testProjectID, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectServiceEnabled: %v", err)
	}
	if len(granter.groupRoles) != 1 || granter.groupRoles[0] != PullerRoleName || granter.groupIDs[0] != testProjectID {
		t.Fatalf("group granted %v on %v, want %s on %s", granter.groupRoles, granter.groupIDs, PullerRoleName, testProjectID)
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledTreatsAnAlreadyGrantedGroupAsSuccess(t *testing.T) {
	// Arrange: re-enabling converges (ADR-0098 idempotency)
	granter := &fakeProjectAgentGranter{groupErr: status.Error(codes.AlreadyExists, "exists")}
	server := NewServiceOperatorServer(&fakePurger{}, granter)

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(testProjectID, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("err = %v, want success", err)
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledFailsWhenTheGroupGrantFails(t *testing.T) {
	// Arrange: enabling must not report success while the cache could not sync the Project
	granter := &fakeProjectAgentGranter{groupErr: errors.New("iam down")}
	server := NewServiceOperatorServer(&fakePurger{}, granter)

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(testProjectID, trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("err = %v, want Internal", err)
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledFailsWhenTheGrantFails(t *testing.T) {
	// Arrange: enabling must not report success while pulls would be denied
	server := NewServiceOperatorServer(&fakePurger{}, &fakeProjectAgentGranter{err: errors.New("iam down")})

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(testProjectID, trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("err = %v, want Internal", err)
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledSkipsTheGrantForUntrustedCallers(t *testing.T) {
	// Arrange
	granter := &fakeProjectAgentGranter{}
	server := NewServiceOperatorServer(&fakePurger{}, granter)

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(testProjectID, plainUserHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied || len(granter.gotRoles) != 0 {
		t.Fatalf("err = %v, grants = %v, want PermissionDenied and no grant", err, granter.gotRoles)
	}
}

func TestServiceOperatorServerDeclaresThePullerRoleGrantable(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakePurger{}, &fakeProjectAgentGranter{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	got := resp.GetLifecycle().GetGrantableRoles()
	if len(got) != 1 || got[0] != PullerRoleName {
		t.Fatalf("grantable_roles = %v, want [%s]", got, PullerRoleName)
	}
}

func TestServiceOperatorServerOnProjectServiceEnabledRejectsEmptyProjectAndUntrustedCallers(t *testing.T) {
	tests := []struct {
		name    string
		project string
		headers map[string]string
		want    connect.Code
	}{
		{"empty project id", "", trustedSystemServiceHeaders, connect.CodeInvalidArgument},
		{"plain user", testProjectID, plainUserHeaders, connect.CodePermissionDenied},
		{"operator is not a trusted system service", testProjectID, operatorHeaders, connect.CodePermissionDenied},
		{"no principal", testProjectID, map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			server := NewServiceOperatorServer(&fakePurger{}, &fakeProjectAgentGranter{})

			// Act
			_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), enabledAs(tt.project, tt.headers)))

			// Assert
			var ce *connect.Error
			if !errors.As(err, &ce) || ce.Code() != tt.want {
				t.Fatalf("err = %v, want code %v", err, tt.want)
			}
		})
	}
}
