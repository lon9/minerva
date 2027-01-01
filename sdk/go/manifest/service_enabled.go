package manifest

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

// IsServiceNotEnabled reports whether err is a service's refusal because the
// Project has not enabled it (ADR-0100). Such a service holds no resources, so
// a reader may treat it as empty; any other failure is still a failure.
func IsServiceNotEnabled(err error) bool {
	return status.Code(err) == codes.FailedPrecondition &&
		strings.Contains(status.Convert(err).Message(), "is not enabled on project")
}

// AbsentWhenDisabled reads a service that the Project has not enabled as "no
// such resource": a plan may use such a service, and applying it after
// enabling the service creates the resource. Any other read failure still
// fails. The returned Finder reads releases and Secret versions when f does.
func AbsentWhenDisabled(f Finder) Finder { return absentWhenDisabled{f} }

type absentWhenDisabled struct{ finder Finder }

var _ GrantReader = absentWhenDisabled{}

func (a absentWhenDisabled) Find(ctx context.Context, res Resolved, refIDs map[string]string) (proto.Message, error) {
	live, err := a.finder.Find(ctx, res, refIDs)
	if IsServiceNotEnabled(err) {
		return nil, nil
	}
	return live, err
}

func (a absentWhenDisabled) CurrentRelease(ctx context.Context, res Resolved, applicationID, activeReleaseID string) (*CurrentRelease, error) {
	rf, ok := a.finder.(ReleaseFinder)
	if !ok {
		return nil, errors.New("release cannot be planned: the finder cannot read releases")
	}
	current, err := rf.CurrentRelease(ctx, res, applicationID, activeReleaseID)
	if IsServiceNotEnabled(err) {
		return nil, nil
	}
	return current, err
}

func (a absentWhenDisabled) SecretVersions(ctx context.Context, projectID, secretID string) ([]*secretv1.SecretVersion, error) {
	vf, ok := a.finder.(SecretVersionFinder)
	if !ok {
		return nil, errors.New("the finder cannot read secret versions")
	}
	return vf.SecretVersions(ctx, projectID, secretID)
}

// The grant reads are of IAM, which every Project has.
func (a absentWhenDisabled) reader() (GrantReader, error) {
	r, ok := a.finder.(GrantReader)
	if !ok {
		return nil, errNoGrantReader
	}
	return r, nil
}

// Roles implements GrantReader.
func (a absentWhenDisabled) Roles(ctx context.Context, projectID string) ([]*iamv1.Role, error) {
	r, err := a.reader()
	if err != nil {
		return nil, err
	}
	return r.Roles(ctx, projectID)
}

// ServiceAccounts implements GrantReader.
func (a absentWhenDisabled) ServiceAccounts(ctx context.Context, projectID string) ([]*iamv1.ServiceAccount, error) {
	r, err := a.reader()
	if err != nil {
		return nil, err
	}
	return r.ServiceAccounts(ctx, projectID)
}

// RoleBindings implements GrantReader.
func (a absentWhenDisabled) RoleBindings(ctx context.Context, projectID string) ([]*iamv1.RoleBinding, error) {
	r, err := a.reader()
	if err != nil {
		return nil, err
	}
	return r.RoleBindings(ctx, projectID)
}

// WorkloadBindings implements GrantReader.
func (a absentWhenDisabled) WorkloadBindings(ctx context.Context, projectID, serviceAccountID string) ([]*iamv1.WorkloadIdentityBinding, error) {
	r, err := a.reader()
	if err != nil {
		return nil, err
	}
	return r.WorkloadBindings(ctx, projectID, serviceAccountID)
}

// ServiceAccountPermissions implements GrantReader.
func (a absentWhenDisabled) ServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) ([]string, error) {
	r, err := a.reader()
	if err != nil {
		return nil, err
	}
	return r.ServiceAccountPermissions(ctx, projectID, serviceAccountID)
}

// DelegationRefusal implements GrantReader.
func (a absentWhenDisabled) DelegationRefusal(ctx context.Context, projectID, serviceAccountID string) (string, error) {
	r, err := a.reader()
	if err != nil {
		return "", err
	}
	return r.DelegationRefusal(ctx, projectID, serviceAccountID)
}
