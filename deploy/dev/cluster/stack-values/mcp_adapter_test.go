package stackvalues

import (
	"fmt"
	"strings"
	"testing"
)

// The operator listener calls IamPlatformAdminService on the internal entryPoint
// (ADR-0036), which only admits the namespaces in internalFrom.
func TestMCPAdapterMayReachTheInternalEntryPoint(t *testing.T) {
	_, adapter := execRelease(t, "mcp-adapter")
	if got := lookup(adapter, "config.platformAdminEndpoint"); !strings.HasPrefix(got, "traefik-internal.") {
		t.Skipf("platformAdminEndpoint = %q: the internal entryPoint is not used", got)
	}
	_, traefik := execRelease(t, "traefik")
	peers := fmt.Sprint(lookupAny(traefik, "networkPolicy.internalFrom"))
	if !strings.Contains(peers, "kubernetes.io/metadata.name:mcp-adapter]") {
		t.Error("traefik networkPolicy.internalFrom does not admit the mcp-adapter namespace")
	}
}
