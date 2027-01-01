package manifest

import (
	maps0 "maps"
	"regexp"
	"strings"

	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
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

// Kind is a manifest resource kind (ADR-0130 decision 10).
type Kind string

const (
	KindEnvironment  Kind = "Environment"
	KindApplication  Kind = "Application"
	KindFunction     Kind = "Function"
	KindJob          Kind = "Job"
	KindVolume       Kind = "Volume"
	KindDatabase     Kind = "Database"
	KindKV           Kind = "KVStore"
	KindTopic        Kind = "Topic"
	KindSubscription Kind = "Subscription"
	KindBucket       Kind = "Bucket"
	KindCustomDomain Kind = "CustomDomain"
	KindConfig       Kind = "Config"
	KindSecret       Kind = "Secret"

	// The IAM kinds (ADR-0180).
	KindServiceAccount          Kind = "ServiceAccount"
	KindRole                    Kind = "Role"
	KindRoleBinding             Kind = "RoleBinding"
	KindWorkloadIdentityBinding Kind = "WorkloadIdentityBinding"

	apiVersionCurrent = "minerva.dev/v1"
)

var (
	dns1035 = regexp.MustCompile(`^[a-z]([-a-z0-9]*[a-z0-9])?$`)
	dns1123 = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

// nameRule is the client-side shape check for metadata.name. The server
// stays the authority; this only rejects typos before any RPC is made.
type nameRule struct {
	re     *regexp.Regexp // nil: any non-empty name
	maxLen int
}

var (
	ruleWorkload = nameRule{re: dns1035, maxLen: 40}
	ruleMessage  = nameRule{re: dns1035, maxLen: 63}
	ruleBucket   = nameRule{re: dns1123, maxLen: 63}
	ruleAny      = nameRule{maxLen: 253}
)

func (r nameRule) valid(name string) bool {
	if name == "" || len(name) > r.maxLen {
		return false
	}
	return r.re == nil || r.re.MatchString(name)
}

// kindSpec describes how one kind maps onto its protobuf Create request.
type kindSpec struct {
	newSpec func() proto.Message
	name    nameRule
	// projectScoped kinds live directly under a Project; metadata.environment
	// is meaningless for them and rejected.
	projectScoped bool
	// namespace groups kinds whose names share one uniqueness space within
	// an Environment (Application and Function, ADR-0130 decision 4).
	namespace string
	// reserved maps a normalized spec field name to why it is not allowed in
	// spec: identity and scope come from metadata or references.
	reserved map[string]string
	// refs maps a refs key to the kind it points at. Targets are matched by
	// name within the referrer's scope; a target absent from the manifest is
	// assumed to exist already.
	refs map[string]Kind
	// refGroups lists sets of refs keys of which exactly one must be given
	// (a one-element group makes that ref required).
	refGroups [][]string
}

const (
	byMetadata = "is set from metadata and must not appear in spec"
	byRef      = "is set through a reference, not by id, and must not appear in spec"
	byManager  = "is set by apply (--manager) and must not appear in spec"
)

func reservedFor(reason string, fields ...string) map[string]string {
	m := make(map[string]string, len(fields))
	for _, f := range fields {
		m[normalizeField(f)] = reason
	}
	return m
}

func mergeReserved(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		maps0.Copy(out, m)
	}
	return out
}

// normalizeField folds snake_case and lowerCamelCase to one comparable form.
func normalizeField(f string) string {
	return strings.ToLower(strings.ReplaceAll(f, "_", ""))
}

var scope = reservedFor(byMetadata, "project_id", "environment_id")

var kinds = map[Kind]kindSpec{
	KindEnvironment: {
		newSpec: func() proto.Message { return &projectv1.CreateEnvironmentRequest{} }, name: ruleAny,
		projectScoped: true, reserved: reservedFor(byMetadata, "project_id", "name"),
	},
	KindApplication: {
		newSpec: func() proto.Message { return &applicationv1.CreateApplicationRequest{} }, name: ruleWorkload,
		namespace: "workload", reserved: mergeReserved(scope, reservedFor(byMetadata, "name")),
	},
	KindFunction: {
		newSpec: func() proto.Message { return &functionv1.CreateFunctionRequest{} }, name: ruleWorkload,
		namespace: "workload", reserved: mergeReserved(scope, reservedFor(byMetadata, "name")),
	},
	KindJob: {
		newSpec: func() proto.Message { return &applicationv1.CreateJobRequest{} }, name: ruleWorkload,
		reserved: mergeReserved(scope, reservedFor(byMetadata, "name")),
	},
	KindVolume: {
		newSpec: func() proto.Message { return &applicationv1.CreateVolumeRequest{} }, name: ruleWorkload,
		reserved: mergeReserved(scope, reservedFor(byMetadata, "name")),
	},
	KindDatabase: {
		newSpec: func() proto.Message { return &databasev1.CreateDatabaseRequest{} }, name: ruleWorkload,
		reserved: mergeReserved(scope, reservedFor(byMetadata, "name")),
	},
	KindKV: {
		newSpec: func() proto.Message { return &kvv1.CreateKVStoreRequest{} }, name: ruleWorkload,
		reserved: mergeReserved(scope, reservedFor(byMetadata, "name")),
	},
	KindTopic: {
		newSpec: func() proto.Message { return &pubsubv1.CreateTopicRequest{} }, name: ruleMessage,
		projectScoped: true, reserved: reservedFor(byMetadata, "project_id", "name"),
	},
	KindSubscription: {
		newSpec: func() proto.Message { return &pubsubv1.CreateSubscriptionRequest{} }, name: ruleMessage,
		projectScoped: true,
		reserved:      mergeReserved(reservedFor(byMetadata, "project_id", "name"), reservedFor(byRef, "topic_id")),
		refs:          map[string]Kind{"topic": KindTopic}, refGroups: [][]string{{"topic"}},
	},
	KindBucket: {
		newSpec: func() proto.Message { return &storagev1.CreateBucketRequest{} }, name: ruleBucket,
		projectScoped: true,
		reserved:      mergeReserved(reservedFor(byMetadata, "project_id", "name"), reservedFor("is informational only and not part of the manifest", "environment_ref")),
	},
	KindCustomDomain: {
		newSpec: func() proto.Message { return &routingv1.CreateCustomDomainRequest{} }, name: ruleAny,
		reserved:  mergeReserved(scope, reservedFor(byMetadata, "hostname"), reservedFor(byRef, "application_id", "function_id")),
		refs:      map[string]Kind{"application": KindApplication, "function": KindFunction},
		refGroups: [][]string{{"application", "function"}},
	},
	// A Secret is declared without its value: versions are added with the CLI,
	// SDK or Console (ADR-0153).
	KindSecret: {
		newSpec: func() proto.Message { return &secretv1.CreateSecretRequest{} }, name: ruleWorkload,
		projectScoped: true, reserved: reservedFor(byMetadata, "project_id", "name"),
	},
	// A declared ServiceAccount is for Workload Identity only: no static
	// credentials are ever issued for it (ADR-0180).
	KindServiceAccount: {
		newSpec: func() proto.Message { return &iamv1.CreateServiceAccountRequest{} }, name: ruleMessage,
		projectScoped: true,
		reserved: mergeReserved(reservedFor(byMetadata, "project_id", "name"),
			reservedFor("is always set by apply: a declared ServiceAccount gets no static credentials", "skip_client_credentials")),
	},
	KindRole: {
		newSpec: func() proto.Message { return &iamv1.CreateCustomRoleRequest{} }, name: ruleAny,
		projectScoped: true, reserved: reservedFor(byMetadata, "project_id", "name"),
	},
	// The two bindings name what they grant through refs, so that a manifest
	// can only grant to what it declares. metadata.name identifies them within
	// the manifest and is not stored.
	KindRoleBinding: {
		newSpec: func() proto.Message { return &iamv1.CreateRoleBindingRequest{} }, name: ruleMessage,
		projectScoped: true,
		reserved:      mergeReserved(reservedFor(byMetadata, "project_id"), reservedFor(byRef, "principal", "role_id")),
		refs:          map[string]Kind{"serviceAccount": KindServiceAccount, "role": KindRole},
		refGroups:     [][]string{{"serviceAccount"}, {"role"}},
	},
	KindWorkloadIdentityBinding: {
		newSpec: func() proto.Message { return &iamv1.CreateWorkloadIdentityBindingRequest{} }, name: ruleMessage,
		reserved: mergeReserved(scope, reservedFor(byRef, "service_account_id", "application_id", "function_id", "job_id")),
		refs: map[string]Kind{"serviceAccount": KindServiceAccount, "application": KindApplication,
			"function": KindFunction, "job": KindJob},
		refGroups: [][]string{{"serviceAccount"}, {"application", "function", "job"}},
	},
	KindConfig: {
		newSpec: func() proto.Message { return &configv1.CreateConfigRevisionRequest{} }, name: ruleWorkload,
		reserved: mergeReserved(scope, reservedFor(byMetadata, "config_name")),
	},
}

// Every kind that has labels keeps them out of spec: the manager label is
// written by apply from --manager, never by the manifest (ADR-0130 decision 16).
func init() {
	for kind, ks := range kinds {
		if kind == KindConfig {
			continue
		}
		ks.reserved = mergeReserved(ks.reserved, reservedFor(byManager, "labels"))
		kinds[kind] = ks
	}
}
