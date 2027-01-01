package manifest

import (
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// nameFields overrides the Create request field that carries metadata.name;
// every other kind uses "name".
var nameFields = map[Kind]string{
	KindConfig:       "config_name",
	KindCustomDomain: "hostname",
}

// refFields maps a refs key to the Create request field holding its id.
var refFields = map[string]string{
	"topic":       "topic_id",
	"application": "application_id",
	"function":    "function_id",
	"job":         "job_id",
	// A RoleBinding's ServiceAccount is its principal instead.
	"serviceAccount": "service_account_id",
	"role":           "role_id",
}

// updater describes the Update RPC of a kind. Kinds without an entry (Config)
// have no Update: a difference there is a new revision. Bucket and CustomDomain
// can update their labels only; every other difference is a replacement.
type updater struct {
	newRequest func() proto.Message
	// requestID is the Update request field naming the resource; liveID is
	// the same id on the live resource.
	requestID, liveID string
}

var updaters = map[Kind]updater{
	KindEnvironment:  {func() proto.Message { return &projectv1.UpdateEnvironmentRequest{} }, "environment_id", "environment_id"},
	KindApplication:  {func() proto.Message { return &applicationv1.UpdateApplicationRequest{} }, "application_id", "application_id"},
	KindFunction:     {func() proto.Message { return &functionv1.UpdateFunctionRequest{} }, "function_id", "function_id"},
	KindJob:          {func() proto.Message { return &applicationv1.UpdateJobRequest{} }, "job_id", "job_id"},
	KindVolume:       {func() proto.Message { return &applicationv1.UpdateVolumeRequest{} }, "volume_id", "volume_id"},
	KindDatabase:     {func() proto.Message { return &databasev1.UpdateDatabaseRequest{} }, "database_id", "database_id"},
	KindKV:           {func() proto.Message { return &kvv1.UpdateKVStoreRequest{} }, "kv_store_id", "kv_store_id"},
	KindTopic:        {func() proto.Message { return &pubsubv1.UpdateTopicRequest{} }, "topic_id", "topic_id"},
	KindSubscription: {func() proto.Message { return &pubsubv1.UpdateSubscriptionRequest{} }, "subscription_id", "subscription_id"},
	KindBucket:       {func() proto.Message { return &storagev1.UpdateBucketRequest{} }, "bucket_name", "name"},
	KindCustomDomain: {func() proto.Message { return &routingv1.UpdateCustomDomainRequest{} }, "custom_domain_id", "custom_domain_id"},
	KindSecret:       {func() proto.Message { return &secretv1.UpdateSecretRequest{} }, "secret_id", "secret_id"},
	KindRole:         {func() proto.Message { return &iamv1.UpdateCustomRoleRequest{} }, "role_id", "role_id"},
}

// CreateRequest builds the Create request for a declared resource: the spec
// plus the identity (name), scope (project, environment) and reference ids
// that the manifest keeps out of spec. refIDs maps each refs key to the id
// of the resource it points at. The declared spec is not modified.
func CreateRequest(res Resolved, refIDs map[string]string) (proto.Message, error) {
	if res.EnvironmentPending {
		return nil, errors.New("the environment does not exist yet; create it first")
	}
	req := proto.Clone(res.Spec)
	m := req.ProtoReflect()
	nameField := "name"
	if f, ok := nameFields[res.Kind]; ok {
		nameField = f
	}
	setString(m, "project_id", res.ProjectID)
	setString(m, "environment_id", res.EnvironmentID)
	setString(m, nameField, res.Metadata.Name)
	for key, target := range res.Refs {
		id := refIDs[key]
		if id == "" {
			return nil, fmt.Errorf("reference %s %q has no resolved id", key, target)
		}
		setString(m, refFields[key], id)
	}
	switch r := req.(type) {
	case *iamv1.CreateServiceAccountRequest:
		r.SkipClientCredentials = true
	case *iamv1.CreateRoleBindingRequest:
		r.Principal = &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: refIDs["serviceAccount"]}
	}
	return req, nil
}

// UpdateRequest builds the Update request that applies change.Paths from the
// declaration to the live resource. Only those paths are sent, with the live
// etag so a concurrent change fails with ABORTED instead of being overwritten.
func UpdateRequest(res Resolved, live proto.Message, change Change) (proto.Message, error) {
	u, ok := updaters[res.Kind]
	if !ok {
		return nil, fmt.Errorf("%s cannot be updated in place", res.Kind)
	}
	req := u.newRequest()
	m := req.ProtoReflect()
	setString(m, "project_id", res.ProjectID)
	setString(m, "environment_id", res.EnvironmentID)

	lm := live.ProtoReflect()
	if fd := lm.Descriptor().Fields().ByName(protoreflect.Name(u.liveID)); fd != nil {
		setString(m, u.requestID, lm.Get(fd).String())
	}

	resource := m.Mutable(m.Descriptor().Fields().ByName("resource")).Message()
	if fd := lm.Descriptor().Fields().ByName("etag"); fd != nil {
		setString(resource, "etag", lm.Get(fd).String())
	}
	src := proto.Clone(res.Spec).ProtoReflect()
	for _, p := range change.Paths {
		if err := copyPath(resource, src, strings.Split(p, ".")); err != nil {
			return nil, fmt.Errorf("%s %q: %w", res.Kind, res.Metadata.Name, err)
		}
	}
	mask := &fieldmaskpb.FieldMask{Paths: append([]string(nil), change.Paths...)}
	m.Set(m.Descriptor().Fields().ByName("update_mask"), protoreflect.ValueOfMessage(mask.ProtoReflect()))
	return req, nil
}

// setString sets a string field when the message has it; absent fields (a
// kind without that scope) are skipped.
func setString(m protoreflect.Message, name, value string) {
	if value == "" {
		return
	}
	if fd := m.Descriptor().Fields().ByName(protoreflect.Name(name)); fd != nil && fd.Kind() == protoreflect.StringKind {
		m.Set(fd, protoreflect.ValueOfString(value))
	}
}

// copyPath copies the field at path from src into dst, creating the
// intermediate messages in dst.
func copyPath(dst, src protoreflect.Message, path []string) error {
	fd := dst.Descriptor().Fields().ByName(protoreflect.Name(path[0]))
	if fd == nil {
		return fmt.Errorf("unknown field %q", path[0])
	}
	// src is a Create request, dst a resource: same field names, separate
	// descriptors.
	sfd := src.Descriptor().Fields().ByName(fd.Name())
	if sfd == nil {
		return fmt.Errorf("field %q is not in the declared spec", path[0])
	}
	if len(path) > 1 {
		if fd.Message() == nil || fd.IsList() || fd.IsMap() {
			return fmt.Errorf("field %q has no sub-fields", path[0])
		}
		return copyPath(dst.Mutable(fd).Message(), src.Get(sfd).Message(), path[1:])
	}
	if !src.Has(sfd) {
		dst.Clear(fd)
		return nil
	}
	dst.Set(fd, src.Get(sfd))
	return nil
}
