package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// planHashVersion changes when what a hash covers changes.
const planHashVersion = "v1:"

// secretPresent stands for both "create" and "none" of a Secret, so that
// creating a declared Secret to give it a value, between plan and apply, does
// not change the hash.
const secretPresent = "present"

type hashedEntry struct {
	Kind          Kind
	Name          string
	ProjectID     string
	Environment   string
	EnvironmentID string
	Spec          []byte
	Refs          map[string]string
	Release       *hashedRelease
	ReleaseChange *ReleaseChange
	Action        string
	Paths         []string
	Immutable     []string
	// Live holds the current value at each path that would change, in the
	// order of Paths and then Immutable.
	Live         [][]byte
	LiveRevision string
	Grants       []string `json:",omitempty"`
}

type hashedRelease struct {
	Image, ConfigRef   string
	Rollout, Container []byte
}

// PlanHash identifies what a plan would do: the declared resources and, for
// those that would change, the live values being changed. Two plans with the
// same hash make the same writes. It does not cover warnings, server managed
// fields such as etag, or whether a referenced Secret has a version.
func PlanHash(p Plan) (string, error) {
	entries := make([]hashedEntry, 0, len(p.Entries))
	for _, e := range p.Entries {
		h, err := hashEntry(e)
		if err != nil {
			return "", fmt.Errorf("%s %q: %w", e.Resolved.Kind, e.Resolved.Metadata.Name, err)
		}
		entries = append(entries, h)
	}
	// encoding/json writes map keys in order.
	body, err := json.Marshal(entries)
	if err != nil {
		return "", fmt.Errorf("encode plan: %w", err)
	}
	sum := sha256.Sum256(body)
	return planHashVersion + hex.EncodeToString(sum[:]), nil
}

func hashEntry(e Entry) (hashedEntry, error) {
	r := e.Resolved
	spec := r.Spec
	action := string(e.Change.Action)
	if r.Kind == KindSecret {
		// The manager label differs between a Secret apply creates and one that
		// already exists, without any difference in what apply writes.
		spec = withoutManagerLabel(spec)
		if e.Change.Action == ActionCreate || e.Change.Action == ActionNone {
			action = secretPresent
		}
	}
	h := hashedEntry{
		Kind: r.Kind, Name: r.Metadata.Name, ProjectID: r.ProjectID,
		Environment: r.Metadata.Environment, EnvironmentID: r.EnvironmentID,
		Refs: r.Refs, ReleaseChange: e.Release,
		Action: action, Paths: e.Change.Paths, Immutable: e.Change.Immutable,
		Grants: e.Grants,
	}
	var err error
	if h.Spec, err = canonical(spec); err != nil {
		return h, err
	}
	if h.Release, err = hashRelease(r.Release); err != nil {
		return h, err
	}
	if e.Live == nil || e.Change.Action == ActionNone {
		return h, nil
	}
	for _, path := range append(append([]string{}, e.Change.Paths...), e.Change.Immutable...) {
		value, err := canonical(sparseCopy(e.Live.ProtoReflect(), strings.Split(path, ".")).Interface())
		if err != nil {
			return h, err
		}
		h.Live = append(h.Live, value)
	}
	if rev, ok := e.Live.(*configv1.ConfigRevision); ok {
		h.LiveRevision = rev.GetName()
	}
	return h, nil
}

func hashRelease(s *ReleaseSpec) (*hashedRelease, error) {
	if s == nil {
		return nil, nil
	}
	out := &hashedRelease{Image: s.Image, ConfigRef: s.ConfigRef}
	var err error
	if s.Rollout != nil {
		if out.Rollout, err = canonical(s.Rollout); err != nil {
			return nil, err
		}
	}
	if s.Container != nil {
		if out.Container, err = canonical(s.Container); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// canonical serializes m the same way every time within one binary, which is
// all a plan hash needs: the server that compares it is the one that made it.
func canonical(m proto.Message) ([]byte, error) {
	return proto.MarshalOptions{Deterministic: true}.Marshal(m)
}

// sparseCopy is a copy of m holding only the field at path.
func sparseCopy(m protoreflect.Message, path []string) protoreflect.Message {
	out := m.New()
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(path[0]))
	if fd == nil || !m.Has(fd) {
		return out
	}
	if len(path) == 1 {
		out.Set(fd, m.Get(fd))
		return out
	}
	out.Set(fd, protoreflect.ValueOfMessage(sparseCopy(m.Get(fd).Message(), path[1:])))
	return out
}

func withoutManagerLabel(spec proto.Message) proto.Message {
	out := proto.Clone(spec)
	m := out.ProtoReflect()
	fd := m.Descriptor().Fields().ByName("labels")
	if fd == nil || !fd.IsMap() || !m.Has(fd) {
		return out
	}
	labels := m.Mutable(fd).Map()
	labels.Clear(protoreflect.ValueOfString(ManagedByLabel).MapKey())
	if labels.Len() == 0 {
		m.Clear(fd)
	}
	return out
}
