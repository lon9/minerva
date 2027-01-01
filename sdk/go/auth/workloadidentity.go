package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultWorkloadIdentityTokenPath is where the platform mounts the
	// projected ServiceAccount token into a Function or Application Pod.
	DefaultWorkloadIdentityTokenPath = "/var/run/secrets/minerva/workload-identity/token"

	exchangeWorkloadIdentityProcedure = "paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken"

	// workloadRefreshMargin renews the access token this long before it
	// expires so a request never starts with a token about to lapse.
	workloadRefreshMargin = time.Minute
	workloadHTTPTimeout   = 10 * time.Second
	// workloadRetryInterval spaces refresh attempts after one failed while the
	// cached token is still usable, so callers are not each held up by a
	// failing exchange.
	workloadRetryInterval = 10 * time.Second
	workloadMaxBodyBytes  = 1 << 20
)

// ErrProjectedTokenNotRotated is returned by Token when the cached access
// token has expired and the projected token on disk is still the one already
// exchanged, so another exchange would be refused. The kubelet rotates the
// projected token at 80% of its lifetime; retry after a short wait.
var ErrProjectedTokenNotRotated = errors.New("projected token has not been rotated since its last exchange")

var errMalformedExchange = errors.New("malformed response")

// WorkloadIdentity authenticates a Function or Application to Minerva as its
// own ServiceAccount: it exchanges the projected Kubernetes token for a
// short-lived access token and caches it until shortly before expiry.
//
// The cache is required, not an optimisation: Hydra accepts a projected
// token's jti only once, so a second exchange of the same token fails (503)
// until the kubelet rotates it. Token therefore never sends a projected token
// twice, and while a refresh cannot succeed it keeps serving the cached access
// token until that expires. Callers must reuse Token's result rather than
// retry the exchange.
//
// It speaks the Connect JSON encoding over plain HTTP so the SDK needs no
// extra dependency; send the returned token as "Authorization: Bearer ...".
type WorkloadIdentity struct {
	baseURL   string
	tokenPath string
	http      *http.Client
	now       func() time.Time

	mu        sync.Mutex
	token     string
	expires   time.Time
	exchanged string    // the projected token behind token; spent once exchanged
	retryAt   time.Time // earliest next refresh attempt after a failure
}

// NewWorkloadIdentity returns a client that exchanges tokens at baseURL (the
// Minerva gateway origin) using the projected token read from tokenPath. An
// empty tokenPath uses DefaultWorkloadIdentityTokenPath.
func NewWorkloadIdentity(baseURL, tokenPath string) *WorkloadIdentity {
	if tokenPath == "" {
		tokenPath = DefaultWorkloadIdentityTokenPath
	}
	return &WorkloadIdentity{
		baseURL:   strings.TrimRight(baseURL, "/"),
		tokenPath: tokenPath,
		http:      &http.Client{Timeout: workloadHTTPTimeout},
		now:       time.Now,
	}
}

// Token returns a valid access token, exchanging the projected token when none
// is cached or the cached one is about to expire. The projected token is
// re-read from disk on every exchange because the kubelet rotates it.
func (w *WorkloadIdentity) Token(ctx context.Context) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	if w.token != "" && now.Before(w.expires.Add(-workloadRefreshMargin)) {
		return w.token, nil
	}
	usable := w.token != "" && now.Before(w.expires)
	if usable && now.Before(w.retryAt) {
		return w.token, nil
	}
	raw, err := os.ReadFile(w.tokenPath)
	if err != nil {
		return "", fmt.Errorf("read projected token: %w", err)
	}
	projected := strings.TrimSpace(string(raw))
	if projected == w.exchanged {
		if usable {
			return w.token, nil
		}
		return "", ErrProjectedTokenNotRotated
	}
	token, expires, err := w.exchangeToken(ctx, projected)
	if err != nil {
		if usable {
			w.retryAt = now.Add(workloadRetryInterval)
			return w.token, nil
		}
		return "", err
	}
	w.token, w.expires, w.exchanged = token, expires, projected
	return w.token, nil
}

func (w *WorkloadIdentity) exchangeToken(ctx context.Context, projected string) (string, time.Time, error) {
	var resp struct {
		AccessToken      string      `json:"accessToken"`
		ExpiresInSeconds json.Number `json:"expiresInSeconds"`
	}
	if err := w.exchange(ctx, map[string]string{"projectedToken": projected}, &resp); err != nil {
		return "", time.Time{}, fmt.Errorf("exchange workload identity token: %w", err)
	}
	seconds, err := resp.ExpiresInSeconds.Int64()
	if err != nil || resp.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("exchange workload identity token: %w", errMalformedExchange)
	}
	return resp.AccessToken, w.now().Add(time.Duration(seconds) * time.Second), nil
}

func (w *WorkloadIdentity) exchange(ctx context.Context, req, resp any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+"/"+exchangeWorkloadIdentityProcedure, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpResp, err := w.http.Do(httpReq)
	if err != nil {
		return err
	}
	defer httpResp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(httpResp.Body, workloadMaxBodyBytes))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if httpResp.StatusCode != http.StatusOK {
		return connectJSONError(httpResp.StatusCode, data)
	}
	// A body that is not the expected JSON is the same failure as one with
	// missing fields: "malformed response" (sdk-common-behavior.md section 5).
	if err := json.Unmarshal(data, resp); err != nil {
		return errMalformedExchange
	}
	return nil
}

// connectJSONError renders a Connect error body ({"code","message"}); a
// non-Connect body (a proxy error page, say) falls back to the HTTP status.
func connectJSONError(status int, data []byte) error {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &e) == nil && e.Code != "" {
		return fmt.Errorf("%s: %s (http %d)", e.Code, e.Message, status)
	}
	return fmt.Errorf("http %d", status)
}
