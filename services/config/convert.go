package config

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// revisionToProto never includes secret values: the CRD holds only references,
// and the values are not readable from the SecretStore at all.
func revisionToProto(r *paasv1beta1.ConfigRevision) *configv1.ConfigRevision {
	return &configv1.ConfigRevision{
		Name:          r.Name,
		ProjectId:     r.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId: r.Labels[paasv1beta1.LabelEnvironmentID],
		ConfigName:    r.Spec.ConfigName,
		Revision:      r.Spec.Revision,
		Data:          r.Spec.Data,
		SecretRefs:    secretRefsToProto(r.Spec.SecretRefs),
		CreateTime:    timestamppb.New(r.CreationTimestamp.Time),
		DatabaseRefs:  databaseRefsToProto(r.Spec.DatabaseRefs),
		KvRefs:        kvRefsToProto(r.Spec.KVRefs),
	}
}

func databaseRefsToProto(refs []paasv1beta1.DatabaseRef) []*configv1.DatabaseRef {
	out := make([]*configv1.DatabaseRef, len(refs))
	for i, r := range refs {
		out[i] = &configv1.DatabaseRef{Name: r.Name, DatabaseId: r.DatabaseID, Key: string(r.Key)}
	}
	return out
}

func databaseRefsFromProto(refs []*configv1.DatabaseRef) []paasv1beta1.DatabaseRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]paasv1beta1.DatabaseRef, len(refs))
	for i, r := range refs {
		out[i] = paasv1beta1.DatabaseRef{Name: r.GetName(), DatabaseID: r.GetDatabaseId(), Key: paasv1beta1.DatabaseCredentialKey(r.GetKey())}
	}
	return out
}

func kvRefsToProto(refs []paasv1beta1.KVRef) []*configv1.KVRef {
	out := make([]*configv1.KVRef, len(refs))
	for i, r := range refs {
		out[i] = &configv1.KVRef{Name: r.Name, KvStoreId: r.KVID, Key: string(r.Key)}
	}
	return out
}

func kvRefsFromProto(refs []*configv1.KVRef) []paasv1beta1.KVRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]paasv1beta1.KVRef, len(refs))
	for i, r := range refs {
		out[i] = paasv1beta1.KVRef{Name: r.GetName(), KVID: r.GetKvStoreId(), Key: paasv1beta1.KVCredentialKey(r.GetKey())}
	}
	return out
}

func secretRefsToProto(refs []paasv1beta1.SecretRef) []*configv1.SecretRef {
	out := make([]*configv1.SecretRef, len(refs))
	for i, r := range refs {
		out[i] = &configv1.SecretRef{Name: r.Name, Secret: r.Secret, Version: r.Version}
	}
	return out
}

func secretRefsFromProto(refs []*configv1.SecretRef) []paasv1beta1.SecretRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]paasv1beta1.SecretRef, len(refs))
	for i, r := range refs {
		out[i] = paasv1beta1.SecretRef{Name: r.GetName(), Secret: r.GetSecret(), Version: r.GetVersion()}
	}
	return out
}
