package platformtls

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultReloadInterval is how often a mounted CA file is read again: a Secret or
// ConfigMap reaches the Pod after the kubelet's own sync, so shorter buys nothing.
const DefaultReloadInterval = 30 * time.Second

// ReloadingClient is an HTTP client that accepts the CA bundle in a file, and
// reads the file again while the process runs: a CA added to the bundle is
// trusted without a restart. A file that no longer parses is rejected and the
// trust in use is kept.
type ReloadingClient struct {
	caFile string
	client *http.Client
	rt     *reloadingTransport

	mu   sync.Mutex
	hash [sha256.Size]byte
}

type reloadingTransport struct {
	current atomic.Pointer[http.Transport]
}

func (t *reloadingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return t.current.Load().RoundTrip(r)
}

// NewReloadingHTTPClient reads caFile (empty means the system roots only) and
// returns a client with the timeout (0 means none). A file that holds no
// certificate is an error.
func NewReloadingHTTPClient(caFile string, timeout time.Duration) (*ReloadingClient, error) {
	rt := &reloadingTransport{}
	c := &ReloadingClient{caFile: caFile, rt: rt, client: &http.Client{Timeout: timeout, Transport: rt}}
	rt.current.Store(http.DefaultTransport.(*http.Transport).Clone())
	if caFile == "" {
		return c, nil
	}
	if err := c.load(); err != nil {
		return nil, err
	}
	return c, nil
}

// Client is the client to hand out once; it follows every reload.
func (c *ReloadingClient) Client() *http.Client { return c.client }

// Reload reads the CA file again and, when its content changed, trusts the new
// bundle for the requests that follow.
func (c *ReloadingClient) Reload() error {
	if c.caFile == "" {
		return nil
	}
	return c.load()
}

func (c *ReloadingClient) load() error {
	pem, err := os.ReadFile(c.caFile)
	if err != nil {
		return fmt.Errorf("platformtls: read CA file: %w", err)
	}
	sum := sha256.Sum256(pem)
	c.mu.Lock()
	defer c.mu.Unlock()
	if sum == c.hash {
		return nil
	}
	trust, err := Load(c.caFile)
	if err != nil {
		return err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = trust.tlsConfig()
	old := c.rt.current.Swap(transport)
	old.CloseIdleConnections()
	c.hash = sum
	return nil
}

// Watch calls Reload every interval until ctx ends, logging a failure when it
// starts and again when it stops. It does not block.
func (c *ReloadingClient) Watch(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if c.caFile == "" {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		failing := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			err := c.Reload()
			switch {
			case err != nil && !failing:
				logger.WarnContext(ctx, "platformtls: cannot reload the CA file, keeping the trust in use", "file", c.caFile, "error", err)
			case err == nil && failing:
				logger.InfoContext(ctx, "platformtls: reloading the CA file works again", "file", c.caFile)
			}
			failing = err != nil
		}
	}()
}
