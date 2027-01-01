package organization_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/services/organization"
)

type fakeAccessRemover struct {
	calls                int
	gotOrg, gotPrincipal string
	err                  error
}

func (f *fakeAccessRemover) RemovePrincipalAccess(_ context.Context, organizationID, principalID string) error {
	f.calls++
	f.gotOrg, f.gotPrincipal = organizationID, principalID
	return f.err
}

func TestMemberService_RemoveMember_RemovesTheMembersProjectAccessAfterTheExclusion(t *testing.T) {
	// Arrange
	members := &fakeMemberRepoForMemberService{getMemberResult: ownerMember(testOrgID, testOwnerID)}
	access := &fakeAccessRemover{}
	svc := organization.NewMemberService(members, organization.WithAccessRemover(access))

	// Act
	err := svc.RemoveMember(context.Background(), testOrgID, testOwnerID, testMemberID)

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if access.calls != 1 || access.gotOrg != testOrgID || access.gotPrincipal != testMemberID {
		t.Fatalf("access remover = %+v, want one call for %s/%s", access, testOrgID, testMemberID)
	}
}

func TestMemberService_RemoveMember_DoesNotTouchAccessWhenTheExclusionIsRefused(t *testing.T) {
	for name, repoErr := range map[string]error{"last owner": organizationrepo.ErrLastOwner} {
		t.Run(name, func(t *testing.T) {
			members := &fakeMemberRepoForMemberService{getMemberResult: ownerMember(testOrgID, testOwnerID), removeMemberErr: repoErr}
			access := &fakeAccessRemover{}
			svc := organization.NewMemberService(members, organization.WithAccessRemover(access))

			err := svc.RemoveMember(context.Background(), testOrgID, testOwnerID, testOwnerID)

			if !errors.Is(err, repoErr) || access.calls != 0 {
				t.Fatalf("err = %v, access calls = %d; want the refusal and no access removal", err, access.calls)
			}
		})
	}
	// A plain member cannot exclude anyone, and nothing is removed.
	members := &fakeMemberRepoForMemberService{getMemberResult: plainMember(testOrgID, testMemberID)}
	access := &fakeAccessRemover{}
	svc := organization.NewMemberService(members, organization.WithAccessRemover(access))
	if err := svc.RemoveMember(context.Background(), testOrgID, testMemberID, "someone"); !errors.Is(err, organization.ErrNotOwner) || access.calls != 0 {
		t.Fatalf("err = %v, access calls = %d", err, access.calls)
	}
}

func TestMemberService_RemoveMember_ARetryAfterAFailedAccessRemovalConverges(t *testing.T) {
	// Arrange: the exclusion succeeded earlier, so the member is gone (ErrNotFound).
	members := &fakeMemberRepoForMemberService{getMemberResult: ownerMember(testOrgID, testOwnerID), removeMemberErr: organizationrepo.ErrNotFound}
	access := &fakeAccessRemover{}
	svc := organization.NewMemberService(members, organization.WithAccessRemover(access))

	// Act
	err := svc.RemoveMember(context.Background(), testOrgID, testOwnerID, testMemberID)

	// Assert: the access is removed again, and the call succeeds.
	if err != nil || access.calls != 1 {
		t.Fatalf("err = %v, access calls = %d; want success and one removal", err, access.calls)
	}
}

func TestMemberService_RemoveMember_ReportsAFailedAccessRemovalSoItIsRetried(t *testing.T) {
	members := &fakeMemberRepoForMemberService{getMemberResult: ownerMember(testOrgID, testOwnerID)}
	access := &fakeAccessRemover{err: errors.New("iam down")}
	svc := organization.NewMemberService(members, organization.WithAccessRemover(access))

	err := svc.RemoveMember(context.Background(), testOrgID, testOwnerID, testMemberID)

	if !errors.Is(err, organization.ErrAccessRemovalFailed) {
		t.Fatalf("err = %v, want ErrAccessRemovalFailed", err)
	}
}
