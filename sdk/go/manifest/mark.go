package manifest

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// ManagedByLabel is the one label key a resource accepts. The SDK keeps its own
// copy because it must not import server packages (pkg/managedlabel.Key).
const ManagedByLabel = "paas.dev/managed-by"

// Marking decides which resources apply records as its own by writing the
// reserved label paas.dev/managed-by (ADR-0130 decision 16). A resource it
// created always carries the mark. One that already existed gets the mark only
// with Adopt, because an implicit mark would put a resource made by hand on
// the list that `apply --prune` deletes. A resource marked by another manager
// is never taken over.
type Marking struct {
	// Manager is the identifier written as the label value. Empty turns
	// marking off.
	Manager string
	Adopt   bool
}

// Apply returns res with the manager label set in its spec when live (nil when
// the resource does not exist yet) should carry it. The declared spec is not
// modified. Labels are compared as a whole set, so the Update that follows
// replaces them: the only key a resource can hold is the reserved one.
func (m Marking) Apply(res Resolved, live proto.Message) Resolved {
	if m.Manager == "" || !m.marks(res.Kind, live) {
		return res
	}
	spec := proto.Clone(res.Spec)
	fd := spec.ProtoReflect().Descriptor().Fields().ByName("labels")
	if fd == nil || !fd.IsMap() {
		return res
	}
	labels := spec.ProtoReflect().Mutable(fd).Map()
	labels.Set(protoreflect.ValueOfString(ManagedByLabel).MapKey(), protoreflect.ValueOfString(m.Manager))
	res.Spec = spec
	return res
}

func (m Marking) marks(kind Kind, live proto.Message) bool {
	if kind == KindConfig {
		return false
	}
	if live == nil {
		return true
	}
	switch owner := managerOf(live); owner {
	case "":
		return m.Adopt
	default:
		return owner == m.Manager
	}
}

// managerOf returns the manager recorded on a live resource, "" when none.
func managerOf(live proto.Message) string {
	if live == nil {
		return ""
	}
	r := live.ProtoReflect()
	fd := r.Descriptor().Fields().ByName("labels")
	if fd == nil || !fd.IsMap() {
		return ""
	}
	labels, key := r.Get(fd).Map(), protoreflect.ValueOfString(ManagedByLabel).MapKey()
	if !labels.Has(key) {
		return ""
	}
	return labels.Get(key).String()
}

// otherManagerWarning explains why a resource that exists was not marked.
func (m Marking) otherManagerWarning(res Resolved, live proto.Message) string {
	owner := managerOf(live)
	if m.Manager == "" || res.Kind == KindConfig || owner == "" || owner == m.Manager {
		return ""
	}
	return fmt.Sprintf("%s %q is managed by %q, not %q; apply updates it but never prunes it", res.Kind, res.Metadata.Name, owner, m.Manager)
}

// DefaultManager is the manager used when none is given: one identifier per
// Project, so two Projects that apply the same manifest never share a mark. It
// fails when rs spans several Projects, because there is no single default.
func DefaultManager(rs []Resolved) (string, error) {
	project := ""
	for _, r := range rs {
		switch {
		case r.ProjectID == "":
		case project == "":
			project = r.ProjectID
		case project != r.ProjectID:
			return "", errors.New("the manifest spans several Projects; name the manager with --manager")
		}
	}
	if project == "" {
		return "", nil
	}
	return "project-" + project, nil
}
