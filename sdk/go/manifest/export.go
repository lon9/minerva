package manifest

import (
	"encoding/json"
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"gopkg.in/yaml.v3"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// liveTypes is the resource message each kind is read as; a live resource of
// any other type is rejected rather than exported with the wrong shape.
var liveTypes = map[Kind]protoreflect.FullName{
	KindEnvironment:  (&projectv1.Environment{}).ProtoReflect().Descriptor().FullName(),
	KindApplication:  (&applicationv1.Application{}).ProtoReflect().Descriptor().FullName(),
	KindFunction:     (&functionv1.Function{}).ProtoReflect().Descriptor().FullName(),
	KindJob:          (&applicationv1.Job{}).ProtoReflect().Descriptor().FullName(),
	KindVolume:       (&applicationv1.Volume{}).ProtoReflect().Descriptor().FullName(),
	KindDatabase:     (&databasev1.Database{}).ProtoReflect().Descriptor().FullName(),
	KindKV:           (&kvv1.KVStore{}).ProtoReflect().Descriptor().FullName(),
	KindTopic:        (&pubsubv1.Topic{}).ProtoReflect().Descriptor().FullName(),
	KindSubscription: (&pubsubv1.Subscription{}).ProtoReflect().Descriptor().FullName(),
	KindBucket:       (&storagev1.Bucket{}).ProtoReflect().Descriptor().FullName(),
	KindCustomDomain: (&routingv1.CustomDomain{}).ProtoReflect().Descriptor().FullName(),
	KindConfig:       (&configv1.ConfigRevision{}).ProtoReflect().Descriptor().FullName(),
	KindSecret:       (&secretv1.Secret{}).ProtoReflect().Descriptor().FullName(),
}

// exportDocument fixes the key order of an exported document.
type exportDocument struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       Kind              `yaml:"kind"`
	Metadata   exportMetadata    `yaml:"metadata"`
	Spec       map[string]any    `yaml:"spec,omitempty"`
	Refs       map[string]string `yaml:"refs,omitempty"`
}

type exportMetadata struct {
	Name        string `yaml:"name"`
	Project     string `yaml:"project,omitempty"`
	Environment string `yaml:"environment,omitempty"`
}

// ExportResource renders a live resource as one manifest document, the inverse
// of Parse: applying the result to the same scope changes nothing.
//
// spec carries the fields the kind's Create request shares with the live
// resource, minus identity and scope (those are metadata) and minus outputs
// such as ids, status and etag, which the Create request does not have.
// meta supplies the names the live resource only holds as ids (project,
// environment); refs maps each refs key to the referenced resource's name.
// Secret values are never exported: a Config only references secrets by name and version.
func ExportResource(kind Kind, live proto.Message, meta Metadata, refs map[string]string) ([]byte, error) {
	ks, ok := kinds[kind]
	if !ok {
		return nil, fmt.Errorf("unknown kind %q (supported: %s)", kind, supportedKinds())
	}
	if want := liveTypes[kind]; live.ProtoReflect().Descriptor().FullName() != want {
		return nil, fmt.Errorf("%s is exported from %s, got %s", kind, want, live.ProtoReflect().Descriptor().FullName())
	}
	if meta.Name == "" {
		return nil, errors.New("metadata.name is required")
	}
	// The same check Parse applies, so an exported document always parses.
	rawRefs := make(map[string]any, len(refs))
	for k, v := range refs {
		rawRefs[k] = v
	}
	if _, err := parseRefs(rawRefs, ks); err != nil {
		return nil, fmt.Errorf("%s %q: %w", kind, meta.Name, err)
	}

	spec := ks.newSpec()
	copyMatching(spec.ProtoReflect(), live.ProtoReflect(), ks.reserved)
	specMap, err := specToMap(spec)
	if err != nil {
		return nil, err
	}

	doc := exportDocument{
		APIVersion: apiVersionCurrent,
		Kind:       kind,
		Metadata:   exportMetadata{Name: meta.Name, Project: meta.Project},
		Spec:       specMap,
		Refs:       refs,
	}
	if !ks.projectScoped {
		doc.Metadata.Environment = meta.Environment
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	// The mark is not part of the manifest (apply writes it from --manager), so
	// it is shown as a comment: the reader sees who prunes this resource.
	if owner := managerOf(live); owner != "" && kind != KindConfig {
		out = append([]byte("# managed-by: "+owner+"\n"), out...)
	}
	return out, nil
}

// copyMatching copies into dst every field that src has with the same name
// and shape, skipping reserved top-level fields. A message field whose type
// differs between the two (a request's settings versus the resource's) is
// descended into; an identical type is copied whole.
func copyMatching(dst, src protoreflect.Message, reserved map[string]string) {
	fields := dst.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if _, skip := reserved[normalizeField(string(fd.Name()))]; skip {
			continue
		}
		sfd := src.Descriptor().Fields().ByName(fd.Name())
		if sfd == nil || sfd.Kind() != fd.Kind() || sfd.Cardinality() != fd.Cardinality() || !src.Has(sfd) {
			continue
		}
		if isPlainMessage(fd) && fd.Message().FullName() != sfd.Message().FullName() {
			copyMatching(dst.Mutable(fd).Message(), src.Get(sfd).Message(), nil)
			continue
		}
		dst.Set(fd, src.Get(sfd))
	}
}

func specToMap(spec proto.Message) (map[string]any, error) {
	body, err := protojson.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("render spec: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("render spec: %w", err)
	}
	return out, nil
}
