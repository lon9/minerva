package protomcp

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp/testdata/testpb"
)

func widgetMethod(t *testing.T, name string) protoreflect.MethodDescriptor {
	t.Helper()
	md := testpb.File_test_proto.Services().ByName("WidgetService").Methods().ByName(protoreflect.Name(name))
	if md == nil {
		t.Fatalf("method %q not found in WidgetService", name)
	}
	return md
}

func TestToolOptionsFor_returnsNilWhenNoOptionSet(t *testing.T) {
	// Arrange: ADR-0035 Decision 1 - an RPC with no
	// `option (paas.mcp.v1.tool) = {...};` at all must not be treated as
	// published (opt-in, not opt-out).
	method := widgetMethod(t, "UnannotatedOp")

	// Act
	opts := toolOptionsFor(method)

	// Assert
	if opts != nil {
		t.Fatalf("toolOptionsFor = %+v, want nil", opts)
	}
}

func TestToolOptionsFor_returnsOptionsWhenSet(t *testing.T) {
	// Arrange
	method := widgetMethod(t, "DeleteWidget")

	// Act
	opts := toolOptionsFor(method)

	// Assert
	if opts == nil {
		t.Fatal("toolOptionsFor = nil, want the configured ToolOptions")
	}
	if !opts.GetDestructive() {
		t.Error("Destructive = false, want true")
	}
	if got := opts.GetConfirmField(); got != "widget_id" {
		t.Errorf("ConfirmField = %q, want %q", got, "widget_id")
	}
}

func TestToolName_derivesMechanicalNameFromServiceAndMethod(t *testing.T) {
	// Arrange: ADR-0035 Decision 2 - "<serviceの簡易名>_<methodのsnake_case>",
	// e.g. WidgetService.GetWidget -> "widget_get_widget". This also guards
	// against the iam_whoami-style naming collisions ADR-0035 Context found:
	// mechanical derivation from service+method is always unique per RPC.
	method := widgetMethod(t, "GetWidget")
	opts := toolOptionsFor(method)

	// Act
	name := toolName(method, opts)

	// Assert
	if want := "widget_get_widget"; name != want {
		t.Errorf("toolName = %q, want %q", name, want)
	}
}

func TestToolName_usesNameOverrideWhenSet(t *testing.T) {
	// Arrange
	method := widgetMethod(t, "CreateWidget")
	opts := toolOptionsFor(method)

	// Act
	name := toolName(method, opts)

	// Assert
	if want := "widget_create"; name != want {
		t.Errorf("toolName = %q, want %q", name, want)
	}
}

func TestServiceShortName_stripsServiceSuffixAndSnakeCases(t *testing.T) {
	tests := []struct {
		serviceName string
		want        string
	}{
		{"WidgetService", "widget"},
		{"IamAdminService", "iam_admin"},
		{"IamPlatformAdminService", "iam_platform_admin"},
	}
	for _, tc := range tests {
		t.Run(tc.serviceName, func(t *testing.T) {
			if got := serviceShortName(tc.serviceName); got != tc.want {
				t.Errorf("serviceShortName(%q) = %q, want %q", tc.serviceName, got, tc.want)
			}
		})
	}
}

func TestToSnakeCase_splitsOnUppercaseBoundaries(t *testing.T) {
	// Arrange: ADR-0035 Decision 2 explicitly rejects clever verb/resource
	// splitting; this is a purely mechanical uppercase-boundary splitter.
	// WhoAmI -> who_am_i exercises the "single-letter run before a lowercase
	// run" case that a naive "insert _ before every uppercase" rule handles
	// correctly here (no consecutive-acronym case like "ID" is in scope for
	// Phase 0's RPC/service names).
	tests := []struct {
		in   string
		want string
	}{
		{"GetCurrentUser", "get_current_user"},
		{"WhoAmI", "who_am_i"},
		{"DeleteProject", "delete_project"},
		{"ListRoleBindings", "list_role_bindings"},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := toSnakeCase(tc.in); got != tc.want {
				t.Errorf("toSnakeCase(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestToolName_isUniquePerRPCAcrossSimilarServiceNames(t *testing.T) {
	// Regression guard for the exact ambiguity ADR-0035's Context section
	// found in the hand-written design: two different services whose
	// methods could plausibly collide under a naive scheme must not produce
	// the same tool name. GetWidget (WidgetService) vs. a hypothetical
	// WidgetAdminService.GetWidget would both mechanically derive distinct
	// names because the full service short name (not just a suffix) feeds
	// the prefix.
	method := widgetMethod(t, "GetWidget")
	opts := toolOptionsFor(method)
	name := toolName(method, opts)

	other := serviceShortName("WidgetAdminService") + "_" + toSnakeCase("GetWidget")

	if name == other {
		t.Fatalf("toolName collided: %q == %q", name, other)
	}
}
