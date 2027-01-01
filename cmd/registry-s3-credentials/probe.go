package main

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

const probeTimeout = 5 * time.Second

// probe checks that the server on addr can serve credentials right now. The
// kubelet's httpGet probes target the Pod IP and cannot reach a loopback-only
// listener, and the image has no shell or curl, so the startup probe execs
// `registry-s3-credentials probe` (ADR-0093 Decision 5).
func probe(ctx context.Context, addr string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/credentials", nil)
	if err != nil {
		return fmt.Errorf("build probe request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("probe %s: %w", addr, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("probe %s: status %d, want 200", addr, resp.StatusCode)
	}
	return nil
}
