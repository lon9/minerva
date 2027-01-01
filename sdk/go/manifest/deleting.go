package manifest

import (
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// DeletingError reports a declared resource that exists only until its deletion
// finishes. It can be neither updated nor left as "unchanged", and its name is
// not free to create again.
type DeletingError struct {
	Kind Kind
	Name string
}

func (e *DeletingError) Error() string {
	return fmt.Sprintf("%s %q is being deleted; plan again once it is gone", e.Kind, e.Name)
}

// refuseDeleting is a *DeletingError when live is on its way out. It is not
// part of Find, which a replacement polls until the old resource is gone.
func refuseDeleting(res Resolved, live proto.Message) error {
	if phaseOf(live) == commonv1.ResourcePhase_RESOURCE_PHASE_DELETING {
		return &DeletingError{Kind: res.Kind, Name: res.Metadata.Name}
	}
	return nil
}

// phaseOf reads status.phase (ADR-0136). Kinds have their own status messages,
// so it goes by field name.
func phaseOf(m proto.Message) commonv1.ResourcePhase {
	const unknown = commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED
	if m == nil {
		return unknown
	}
	r := m.ProtoReflect()
	status := r.Descriptor().Fields().ByName("status")
	if status == nil || status.Kind() != protoreflect.MessageKind || !r.Has(status) {
		return unknown
	}
	s := r.Get(status).Message()
	phase := s.Descriptor().Fields().ByName("phase")
	if phase == nil || phase.Enum() == nil || phase.Enum().FullName() != unknown.Descriptor().FullName() {
		return unknown
	}
	return commonv1.ResourcePhase(s.Get(phase).Enum())
}
