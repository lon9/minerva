// Package protonaming holds the API naming rules (proto/README.md) as a test
// over the compiled descriptors, so a new message cannot reintroduce the
// spellings IMP-47 removed (PX-12).
package protonaming_test

import (
	"sort"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/lon9/minerva/proto/paas/ai/v1"
	apiv1 "github.com/lon9/minerva/proto/paas/api/v1"
	_ "github.com/lon9/minerva/proto/paas/application/v1"
	_ "github.com/lon9/minerva/proto/paas/audit/v1"
	_ "github.com/lon9/minerva/proto/paas/build/v1"
	_ "github.com/lon9/minerva/proto/paas/common/v1"
	_ "github.com/lon9/minerva/proto/paas/config/v1"
	_ "github.com/lon9/minerva/proto/paas/database/v1"
	_ "github.com/lon9/minerva/proto/paas/events/v1"
	_ "github.com/lon9/minerva/proto/paas/function/v1"
	_ "github.com/lon9/minerva/proto/paas/iam/v1"
	_ "github.com/lon9/minerva/proto/paas/metering/v1"
	_ "github.com/lon9/minerva/proto/paas/notification/v1"
	_ "github.com/lon9/minerva/proto/paas/organization/v1"
	_ "github.com/lon9/minerva/proto/paas/project/v1"
	_ "github.com/lon9/minerva/proto/paas/pubsub/v1"
	_ "github.com/lon9/minerva/proto/paas/registry/v1"
	_ "github.com/lon9/minerva/proto/paas/release/v1"
	_ "github.com/lon9/minerva/proto/paas/routing/v1"
	_ "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	_ "github.com/lon9/minerva/proto/paas/storage/v1"
	_ "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

func eachMessage(t *testing.T, visit func(protoreflect.MessageDescriptor)) {
	t.Helper()
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(fd.Package()), "paas.") {
			return true
		}
		var walk func(msgs protoreflect.MessageDescriptors)
		walk = func(msgs protoreflect.MessageDescriptors) {
			for i := 0; i < msgs.Len(); i++ {
				m := msgs.Get(i)
				if !m.IsMapEntry() {
					visit(m)
					walk(m.Messages())
				}
			}
		}
		walk(fd.Messages())
		return true
	})
}

func TestTimestampFieldsAreNamedCreateTimeAndUpdateTime(t *testing.T) {
	var bad []string
	eachMessage(t, func(m protoreflect.MessageDescriptor) {
		for i := 0; i < m.Fields().Len(); i++ {
			switch name := m.Fields().Get(i).Name(); name {
			case "created_at", "updated_at", "create_at", "update_at":
				bad = append(bad, string(m.FullName())+"."+string(name))
			}
		}
	})
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("use create_time / update_time instead of: %v", bad)
	}
}

func TestIdentifiersAreNamedAfterTheirResource(t *testing.T) {
	var bad []string
	eachMessage(t, func(m protoreflect.MessageDescriptor) {
		if m.Fields().ByName("id") != nil {
			bad = append(bad, string(m.FullName()))
		}
	})
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("a bare `id` field must be <resource>_id (e.g. project_id) in: %v", bad)
	}
}

func TestUpdateRequestsCarryAnUpdateMask(t *testing.T) {
	var bad []string
	eachMessage(t, func(m protoreflect.MessageDescriptor) {
		name := string(m.Name())
		if !strings.HasPrefix(name, "Update") || !strings.HasSuffix(name, "Request") {
			return
		}
		if m.Fields().ByName("update_mask") == nil || m.Fields().ByName("resource") == nil {
			bad = append(bad, string(m.FullName()))
		}
	})
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("Update requests take `resource` + `update_mask`; these do not: %v", bad)
	}
}

// A write-only value (API key, client secret) lives in the `resource` of an
// Update request so the mask can name it; marking it input_only is what tells
// readers and the server that it is never returned. Anywhere else the mark has
// no meaning, so it is refused.
func TestInputOnlyFieldsAreOnlyInUpdateResources(t *testing.T) {
	updateResources := map[protoreflect.FullName]bool{}
	eachMessage(t, func(m protoreflect.MessageDescriptor) {
		name := string(m.Name())
		if !strings.HasPrefix(name, "Update") || !strings.HasSuffix(name, "Request") {
			return
		}
		if f := m.Fields().ByName("resource"); f != nil && f.Message() != nil {
			updateResources[f.Message().FullName()] = true
		}
	})
	var bad []string
	count := 0
	eachMessage(t, func(m protoreflect.MessageDescriptor) {
		for i := 0; i < m.Fields().Len(); i++ {
			f := m.Fields().Get(i)
			if v, _ := proto.GetExtension(f.Options(), apiv1.E_InputOnly).(bool); !v {
				continue
			}
			count++
			if !updateResources[m.FullName()] {
				bad = append(bad, string(f.FullName()))
			}
		}
	})
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("input_only is for write-only fields of an Update request's resource, not: %v", bad)
	}
	if count == 0 {
		t.Error("no input_only field found: the API key and client secret fields lost their mark")
	}
}
