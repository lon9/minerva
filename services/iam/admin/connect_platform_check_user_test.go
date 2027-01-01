package admin_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/connecttest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func TestPlatformServer_CheckUser_AnswersWhetherThePrincipalIsAUser(t *testing.T) {
	const userID = "0b7c2f0e-6f2b-4c55-9a0e-2b1f8f6f6a11"
	for name, tc := range map[string]struct {
		id       string
		repoErr  error
		want     bool
		wantCode connect.Code
	}{
		"a user":            {id: userID, want: true},
		"an id no user has": {id: "5d9d0d52-0f6e-4a43-bc0b-4c0f4b0b7a22", want: false},
		"not a uuid":        {id: "robot", want: false},
		"empty":             {id: "", wantCode: connect.CodeInvalidArgument},
		"the lookup fails":  {id: userID, repoErr: errors.New("boom"), wantCode: connect.CodeInternal},
	} {
		t.Run(name, func(t *testing.T) {
			s := newUserListingPlatformServer(&fakePlatformUsers{users: []repo.User{{ID: userID}}, getErr: tc.repoErr})

			resp, err := s.CheckUser(connecttest.WithRequest(t, context.Background(), trustedCaller(&iamv1.CheckUserRequest{PrincipalId: tc.id})))

			if tc.wantCode != 0 {
				if connect.CodeOf(err) != tc.wantCode {
					t.Fatalf("code = %v, want %v (err %v)", connect.CodeOf(err), tc.wantCode, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckUser: %v", err)
			}
			if resp.GetIsUser() != tc.want {
				t.Fatalf("is_user = %v, want %v", resp.GetIsUser(), tc.want)
			}
		})
	}
}
