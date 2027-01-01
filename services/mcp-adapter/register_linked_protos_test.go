package mcpadapter

import (
	"strings"
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// The tools these tests see must be the tools the deployed adapter serves:
// a proto package that is not linked into the test binary silently drops its
// tools from every assertion made here.
func TestListRegisteredTools_coversEveryProductionService(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceTenant)

	for _, name := range []string{"registry_list_repositories", "release_list_releases"} {
		if _, ok := tools[name]; !ok {
			t.Errorf("tool %q not registered", name)
		}
	}
	for name := range tools {
		if strings.HasPrefix(name, "widget_") {
			t.Errorf("tool %q is a test fixture, not a production tool", name)
		}
	}
}
