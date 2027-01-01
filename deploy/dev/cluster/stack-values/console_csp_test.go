package stackvalues

import (
	"os"
	"strings"
	"testing"
)

// The Web Console enforces a Content-Security-Policy whose connect-src is pinned
// (ADR-0101). Browsing a bucket sends S3 requests from the browser to the public
// S3 endpoint storage-admin hands out, which is a different origin from the
// Console in the Kind stack, so that origin must be in cspConnectSrcExtra or the
// object list breaks the moment the policy is enforced.
func TestConsoleCSPAllowsThePublicS3Endpoint(t *testing.T) {
	_, storage := execRelease(t, "storage-cell")
	_, console := execRelease(t, "web-console")

	endpoint := lookup(storage, "publicS3Endpoint")
	if endpoint == "" {
		t.Fatal("storage-cell.yaml sets no publicS3Endpoint")
	}
	extra, _ := lookupAny(console, "config.cspConnectSrcExtra").([]any)
	for _, o := range extra {
		if o == endpoint {
			return
		}
	}
	t.Errorf("web-console config.cspConnectSrcExtra = %v, want it to include storage-cell's publicS3Endpoint %q", extra, endpoint)
}

// The browser reaches the public S3 endpoint through Traefik's web entryPoint
// (the port-forward on :8000), so the Kind Traefik must route that Host to
// SeaweedFS. The production router is bound to s3.minerva.example; without a
// Kind router the request falls through to the Console and the object list
// fails with a CORS error.
func TestKindTraefikRoutesThePublicS3Host(t *testing.T) {
	_, storage := execRelease(t, "storage-cell")
	_, traefik := execRelease(t, "traefik")

	endpoint := lookup(storage, "publicS3Endpoint") // http://s3.localtest.me:8000
	host := strings.TrimPrefix(endpoint, "http://")
	host = strings.SplitN(host, ":", 2)[0]
	extra, _ := lookupAny(traefik, "extraDynamicConfig").(map[string]any)
	var routes string
	for _, v := range extra {
		if s, ok := v.(string); ok {
			routes += s
		}
	}
	for _, want := range []string{
		"Host(`" + host + "`)",
		"service: storage-s3", // the shipped service (SeaweedFS S3 gateway), reused by name
		"minerva-storage-s3-ratelimit",
	} {
		if !strings.Contains(routes, want) {
			t.Errorf("traefik extraDynamicConfig lacks %q; the Kind stack cannot serve %s", want, endpoint)
		}
	}
	if strings.Contains(routes, "forwardauth") {
		t.Error("the S3 route must not sit behind ForwardAuth: S3 requests are SigV4-signed (ADR-0101)")
	}
}

// SeaweedFS answers the browser's CORS preflight itself and only for the origins in
// -s3.allowedOrigins. The Kind Console is served on :8000, the Vite dev server on :5173.
func TestStorageShAllowsBothConsoleOrigins(t *testing.T) {
	raw, err := os.ReadFile("../storage.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"http://localhost:5173", "http://localhost:8000"} {
		if !strings.Contains(string(raw), origin) {
			t.Errorf("storage.sh does not allow the Console origin %s for S3 CORS", origin)
		}
	}
}
