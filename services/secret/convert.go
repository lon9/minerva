package secret

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

func (s *Service) secretToProto(in secretrepo.Secret) *secretv1.Secret {
	out := &secretv1.Secret{
		SecretId: in.ID, ProjectId: in.ProjectID, Name: in.Name, Description: in.Description,
		Labels:     managedlabel.OrEmpty(in.Labels),
		CreateTime: timestamppb.New(in.CreateTime), UpdateTime: timestamppb.New(in.UpdateTime),
		Etag:   etag.FromTime(in.UpdateTime),
		TaskId: in.TaskID,
	}
	if in.DeleteTime != nil {
		out.DeleteTime = timestamppb.New(*in.DeleteTime)
		out.PurgeTime = timestamppb.New(in.DeleteTime.Add(s.limits.DeleteGrace))
	}
	return out
}

var stateToProto = map[string]secretv1.SecretVersionState{
	secretrepo.StateEnabled:   secretv1.SecretVersionState_SECRET_VERSION_STATE_ENABLED,
	secretrepo.StateDisabled:  secretv1.SecretVersionState_SECRET_VERSION_STATE_DISABLED,
	secretrepo.StateDestroyed: secretv1.SecretVersionState_SECRET_VERSION_STATE_DESTROYED,
}

func versionToProto(projectID string, v secretrepo.Version) *secretv1.SecretVersion {
	return &secretv1.SecretVersion{
		SecretId: v.SecretID, ProjectId: projectID, Version: v.Number, State: stateToProto[v.State],
		CreateTime: timestamppb.New(v.CreateTime), DestroyTime: optionalTime(v.DestroyTime),
	}
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
