package manifest

import (
	"sort"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	apiv1 "github.com/lon9/minerva/proto/paas/api/v1"
	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
)

// maxDescribeDepth bounds how far nested messages are expanded, so a
// recursive message type cannot produce an unbounded description.
const maxDescribeDepth = 5

// FieldDoc describes one field a manifest may write under spec, named as the
// YAML spells it (lowerCamelCase).
type FieldDoc struct {
	Name string `json:"name"`
	// Type is a scalar kind, "message", "enum" or "map<key,value>".
	Type     string `json:"type"`
	Repeated bool   `json:"repeated,omitempty"`
	// Values lists the accepted names of an enum field.
	Values []string `json:"values,omitempty"`
	// Immutable fields can only change by replacing the resource.
	Immutable bool `json:"immutable,omitempty"`
	// Required fields must be written.
	Required bool `json:"required,omitempty"`
	// Description is the proto's own (paas.mcp.v1.field) text: units, defaults,
	// constraints. It is read from the descriptor, so it cannot drift.
	Description string     `json:"description,omitempty"`
	Fields      []FieldDoc `json:"fields,omitempty"`
}

// KindDoc describes one manifest kind: what its documents may contain.
type KindDoc struct {
	Kind Kind `json:"kind"`
	// Summary says what the kind is for, so a design can choose between kinds
	// that would all pass validation.
	Summary string `json:"summary"`
	// Scope is "environment" (metadata.environment applies) or "project".
	Scope string `json:"scope"`
	// Name states the rule metadata.name must satisfy.
	Name string `json:"name"`
	// Spec lists the writable spec fields.
	Spec []FieldDoc `json:"spec"`
	// Reserved maps spec fields that must not be written to the reason.
	Reserved map[string]string `json:"reserved,omitempty"`
	Refs     map[string]Kind   `json:"refs,omitempty"`
	// RefsNote says where refs is written, for kinds that have any.
	RefsNote  string     `json:"refsNote,omitempty"`
	RefGroups [][]string `json:"refGroups,omitempty"`
	// Release describes the release block of a document that may carry one
	// (Application), which sits beside spec, not under it.
	Release *ReleaseDoc `json:"release,omitempty"`
}

// DescribeKinds returns the description of every kind, sorted by kind. It is
// derived from the same tables Parse validates against, so it cannot drift.
func DescribeKinds() []KindDoc {
	out := make([]KindDoc, 0, len(kinds))
	for kind, ks := range kinds {
		scope := "environment"
		if ks.projectScoped {
			scope = "project"
		}
		desc := ks.newSpec().ProtoReflect().Descriptor()
		out = append(out, KindDoc{
			Kind: kind, Summary: kindSummaries[kind], Scope: scope, Name: describe(ks.name),
			Spec:     describeFields(desc, ks.reserved, 0),
			Reserved: reservedByName(desc, ks.reserved),
			Refs:     ks.refs, RefGroups: ks.refGroups, RefsNote: refsNote(ks.refs),
			Release: describeRelease(kind),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// kindSummaries say what each kind is for. They are the part of a description
// the schema cannot derive; a test keeps one per kind.
var kindSummaries = map[Kind]string{
	KindEnvironment:             "A deployment target inside the project, such as staging or production. Environment-scoped kinds live in one Environment.",
	KindApplication:             "A long-running container workload: a web service that receives traffic on a port, or a background worker that is not exposed (it may declare a cluster-internal TCP port). It runs nothing until a release (the image to run) is declared. volumes[].volumeId names a Volume of the same Environment (the name, not the id).",
	KindFunction:                "Serverless code that runs on demand behind its own public hostname, for small HTTP handlers and webhooks where you do not want to run a server. Nothing runs until a version is active.",
	KindJob:                     "A container that runs to completion, once on demand or on a cron schedule. It serves no traffic. It runs the image of a platform Build, and a manifest has no field for an image: a requirement to run a given image cannot be expressed here. settings.volumes[].volumeId names a Volume of the same Environment (the name, not the id).",
	KindVolume:                  "A persistent disk of the Environment, mounted at a path inside a container. accessMode READ_WRITE_ONCE (default) is for one Application or non-overlapping Jobs; READ_WRITE_MANY is shared by Workspaces and one Application, needs RWX enabled on the platform, file locks do not work across Workspaces, and changing accessMode replaces the Volume and deletes its data. The data survives restarts and stop/resume, but there is NO backup and deleting the Volume deletes the data: do not use it for a database (declare a Database instead). An Application that mounts a Volume is updated with Recreate; it runs one replica unless every Volume it mounts is READ_WRITE_MANY. sizeGb can only grow. deletionProtection defaults to true.",
	KindDatabase:                "A managed PostgreSQL database in an Environment. Provisioning is asynchronous.",
	KindKV:                      "A managed Valkey (Redis-compatible) cache in an Environment, reachable over TLS from inside the Environment only. It keeps nothing on disk: stopping it, or changing its plan or evictionPolicy, restarts it and empties it.",
	KindTopic:                   "A message topic for publish/subscribe, project-wide. Producers publish to it; consumers read through Subscriptions.",
	KindSubscription:            "A durable pull subscription on a Topic. Messages are redelivered until acknowledged. A worker consumes from it.",
	KindBucket:                  "An object-storage bucket in the project, for files such as uploads. Versioning is always on.",
	KindCustomDomain:            "Binds your own hostname to a web Application or a Function. The domain is provisioned only after you publish the DNS records it returns.",
	KindSecret:                  "A project-wide secret such as an API token. The manifest declares only that it exists (name, description): its value is added with the CLI, SDK or Console, never written in a manifest. A Config copies a version of it with secretRefs.",
	KindServiceAccount:          "An identity a workload of this manifest runs as, through a WorkloadIdentityBinding. It gets no client secret, and an existing one is only reused when an earlier apply of the same kind created it.",
	KindRole:                    "A custom role: a set of permission keys. Whoever applies it must hold every key.",
	KindRoleBinding:             "Gives a ServiceAccount of this manifest a Role: one declared here, or a built-in one named by refs.role. Removing it from the manifest does not revoke it.",
	KindWorkloadIdentityBinding: "Lets an Application, Function or Job of this manifest act as a ServiceAccount of this manifest.",
	KindConfig:                  "Environment variables for an Environment. Secrets are referenced by name and version through secretRefs, never written in the manifest. kvRefs and databaseRefs name a KVStore or Database of the same Environment (kvStoreId and databaseId hold the name, not the id) and expose one connection value of it.",
}

// ReleaseDoc describes the release block of an Application: the image it runs.
type ReleaseDoc struct {
	Fields []FieldDoc `json:"fields"`
	Note   string     `json:"note"`
}

const releaseNote = "release is a top-level key of the Application document, next to kind, metadata and spec (not inside spec). " +
	"An external image must be pinned by digest (name@sha256:...); a tag alone is rejected. " +
	"configRef names a Config of the same Environment (its name, not a revision); the release runs that Config's newest revision. " +
	"A web Application needs release.container.port; a worker may omit it, or set it to get a cluster-internal Service (never exposed). " +
	"Applying creates the Release and promotes it, so it is rolled out to the Application's traffic per rolloutStrategy. " +
	"Without a release block the Application is created but runs nothing."

const refsNoteText = "refs is a top-level key of the document, next to kind, metadata and spec (not inside spec). " +
	"Each value is the metadata.name of the target resource, for example: refs:\n  application: web"

// refsNote is empty for a kind that has no references.
func refsNote(refs map[string]Kind) string {
	if len(refs) == 0 {
		return ""
	}
	return refsNoteText
}

func describeRelease(kind Kind) *ReleaseDoc {
	if kind != KindApplication {
		return nil
	}
	rollout := (&releasev1.RolloutStrategy{}).ProtoReflect().Descriptor()
	container := (&releasev1.Container{}).ProtoReflect().Descriptor()
	return &ReleaseDoc{
		Note: releaseNote,
		Fields: []FieldDoc{
			{Name: "image", Type: "string", Required: true},
			{Name: "configRef", Type: "string"},
			{Name: "rolloutStrategy", Type: "message", Fields: describeFields(rollout, nil, 1)},
			{Name: "container", Type: "message", Fields: describeFields(container, nil, 1)},
		},
	}
}

// reservedByName keys the reasons by the field's YAML name.
func reservedByName(desc protoreflect.MessageDescriptor, reserved map[string]string) map[string]string {
	out := map[string]string{}
	fields := desc.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if reason, ok := reserved[normalizeField(string(fd.Name()))]; ok {
			out[fd.JSONName()] = reason
		}
	}
	return out
}

func describeFields(desc protoreflect.MessageDescriptor, reserved map[string]string, depth int) []FieldDoc {
	fields := desc.Fields()
	out := make([]FieldDoc, 0, fields.Len())
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if _, skip := reserved[normalizeField(string(fd.Name()))]; skip {
			continue
		}
		out = append(out, describeField(fd, depth))
	}
	return out
}

func describeField(fd protoreflect.FieldDescriptor, depth int) FieldDoc {
	doc := FieldDoc{Name: fd.JSONName(), Repeated: fd.IsList()}
	doc.Immutable, _ = proto.GetExtension(fd.Options(), apiv1.E_Immutable).(bool)
	if opts, ok := proto.GetExtension(fd.Options(), mcpv1.E_Field).(*mcpv1.FieldOptions); ok && opts != nil {
		doc.Description = opts.GetDescription()
	}
	switch {
	case fd.IsMap():
		doc.Type = "map<" + fd.MapKey().Kind().String() + "," + valueType(fd.MapValue()) + ">"
		if fd.MapValue().Message() != nil && depth < maxDescribeDepth {
			doc.Fields = describeFields(fd.MapValue().Message(), nil, depth+1)
		}
	case fd.Enum() != nil:
		doc.Type = "enum"
		values := fd.Enum().Values()
		for i := 0; i < values.Len(); i++ {
			doc.Values = append(doc.Values, string(values.Get(i).Name()))
		}
	case fd.Message() != nil:
		doc.Type = "message"
		if depth < maxDescribeDepth {
			doc.Fields = describeFields(fd.Message(), nil, depth+1)
		}
	default:
		doc.Type = fd.Kind().String()
	}
	return doc
}

func valueType(fd protoreflect.FieldDescriptor) string {
	switch {
	case fd.Message() != nil:
		return "message"
	case fd.Enum() != nil:
		return "enum"
	}
	return fd.Kind().String()
}
