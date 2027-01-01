package organization_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/services/organization"
)

type fakeUserChecker struct {
	calls  int
	isUser bool
	err    error
}

func (f *fakeUserChecker) IsUser(context.Context, string) (bool, error) {
	f.calls++
	return f.isUser, f.err
}

func TestMemberService_AddMember_OnlyAUserCanBecomeOwner(t *testing.T) {
	lookupFailed := errors.New("iam unreachable")
	for name, tc := range map[string]struct {
		role      string
		checker   *fakeUserChecker
		wantErr   error
		wantAdded bool
		wantCalls int
	}{
		"a user becomes owner":                 {role: "owner", checker: &fakeUserChecker{isUser: true}, wantAdded: true, wantCalls: 1},
		"a non-user is refused as owner":       {role: "owner", checker: &fakeUserChecker{}, wantErr: organization.ErrOwnerNotUser, wantCalls: 1},
		"a failed lookup adds nothing":         {role: "owner", checker: &fakeUserChecker{err: lookupFailed}, wantErr: organization.ErrOwnerCheckUnavailable, wantCalls: 1},
		"a plain member is not looked up":      {role: "member", checker: &fakeUserChecker{}, wantAdded: true},
		"without a checker no owner is added":  {role: "owner", wantErr: organization.ErrOwnerCheckUnavailable},
		"without a checker members still work": {role: "member", wantAdded: true},
	} {
		t.Run(name, func(t *testing.T) {
			members := &fakeMemberRepoForMemberService{getMemberResult: ownerMember(testOrgID, testOwnerID)}
			var opts []organization.MemberOption
			if tc.checker != nil {
				opts = append(opts, organization.WithUserChecker(tc.checker))
			}
			svc := organization.NewMemberService(members, opts...)

			_, err := svc.AddMember(context.Background(), testOrgID, testOwnerID, "new-principal", tc.role)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if added := members.gotAddPrincipalID != ""; added != tc.wantAdded {
				t.Fatalf("added = %v, want %v", added, tc.wantAdded)
			}
			if tc.checker != nil && tc.checker.calls != tc.wantCalls {
				t.Fatalf("lookups = %d, want %d", tc.checker.calls, tc.wantCalls)
			}
		})
	}
}
