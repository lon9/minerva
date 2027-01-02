package workloadidentity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	trustIssuersPath = "/admin/trust/grants/jwt-bearer/issuers"
	// trustLifetime bounds a grant; Hydra requires an expiry. Grants are
	// re-registered with the binding, so a long lifetime is not a leak risk.
	trustLifetime = 10 * 365 * 24 * time.Hour
	// trustScope is the scope the JWT Bearer grant may request.
	trustScope = "workload_identity"
)

// IssuerKeySource supplies the public JWKs of a workload cluster's issuer,
// which Hydra should verify that issuer's assertions against (ADR-0097: one
// issuer per cluster). Hydra takes one key per grant at registration time, so
// following the issuer's key rotation is TrustSynchronizer's job.
type IssuerKeySource interface {
	IssuerJWKs(ctx context.Context, issuer string) ([]json.RawMessage, error)
}

// defaultGrantPageSize is how many grants one ListGrants request asks for.
const defaultGrantPageSize = 100

// TrustGrant is a workload identity trust relationship as Hydra reports it.
type TrustGrant struct {
	ID      string
	Subject string
	KeyID   string
}

// HydraTrust registers and removes Hydra JWT Bearer trust relationships
// through Hydra's admin API (ADR-0067).
type HydraTrust struct {
	client   *http.Client
	adminURL string
	jwk      IssuerKeySource
	pageSize int
}

func NewHydraTrust(client *http.Client, adminURL string, jwk IssuerKeySource) *HydraTrust {
	return &HydraTrust{client: client, adminURL: strings.TrimRight(adminURL, "/"), jwk: jwk, pageSize: defaultGrantPageSize}
}

// Trust makes Hydra accept assertions from issuer whose sub is subject, signed
// by any of the issuer's current keys, and returns the id of the first grant.
// If one key fails to register, the grants already created are revoked.
func (t *HydraTrust) Trust(ctx context.Context, issuer, subject string) (string, error) {
	jwks, err := t.jwk.IssuerJWKs(ctx, issuer)
	if err != nil {
		return "", fmt.Errorf("workloadidentity: fetch issuer key: %w", err)
	}
	created := make([]string, 0, len(jwks))
	for _, jwk := range jwks {
		id, err := t.TrustKey(ctx, issuer, subject, jwk)
		if err != nil {
			for _, grantID := range created {
				_ = t.Revoke(ctx, grantID)
			}
			return "", err
		}
		created = append(created, id)
	}
	if len(created) == 0 {
		return "", errors.New("workloadidentity: issuer has no keys to trust")
	}
	return created[0], nil
}

// errTrustConflict is Hydra's 409 to a trust request.
var errTrustConflict = errors.New("workloadidentity: trust request: unexpected status 409")

// TrustKey registers one grant for (issuer, subject) verified by jwk.
//
// Hydra stores the issuer's key with its first grant: it looks the key up and adds it when it is
// missing. Of several requests that bring the same new key at once (the first bindings of a cluster,
// or after its key rotated) one adds it and the others get 409, although their grants are new. The
// key exists by then, so one retry registers them. A grant that really exists answers 409 again.
func (t *HydraTrust) TrustKey(ctx context.Context, issuer, subject string, jwk json.RawMessage) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"issuer":            issuer,
		"subject":           subject,
		"allow_any_subject": false,
		"scope":             []string{trustScope},
		"jwk":               jwk,
		"expires_at":        time.Now().Add(trustLifetime).UTC().Format(time.RFC3339),
	})
	if err != nil {
		return "", fmt.Errorf("workloadidentity: marshal trust request: %w", err)
	}
	id, err := t.postGrant(ctx, payload)
	if errors.Is(err, errTrustConflict) {
		id, err = t.postGrant(ctx, payload)
	}
	return id, err
}

func (t *HydraTrust) postGrant(ctx context.Context, payload []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.adminURL+trustIssuersPath, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("workloadidentity: build trust request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("workloadidentity: trust request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == http.StatusConflict {
			return "", errTrustConflict
		}
		return "", fmt.Errorf("workloadidentity: trust request: unexpected status %d", resp.StatusCode)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ID == "" {
		return "", fmt.Errorf("workloadidentity: trust response has no id: %v", err)
	}
	return out.ID, nil
}

// ListGrants returns the workload identity grants Hydra holds for issuer.
// Grants made for other purposes (a different scope) are not ours to manage
// and are left out.
func (t *HydraTrust) ListGrants(ctx context.Context, issuer string) ([]TrustGrant, error) {
	var grants []TrustGrant
	for offset := 0; ; offset += t.pageSize {
		page, err := t.listPage(ctx, issuer, offset)
		if err != nil {
			return nil, err
		}
		for _, g := range page {
			if len(g.Scope) == 1 && g.Scope[0] == trustScope {
				grants = append(grants, TrustGrant{ID: g.ID, Subject: g.Subject, KeyID: g.PublicKey.KeyID})
			}
		}
		if len(page) < t.pageSize {
			return grants, nil
		}
	}
}

type hydraGrant struct {
	ID        string   `json:"id"`
	Subject   string   `json:"subject"`
	Scope     []string `json:"scope"`
	PublicKey struct {
		KeyID string `json:"kid"`
	} `json:"public_key"`
}

func (t *HydraTrust) listPage(ctx context.Context, issuer string, offset int) ([]hydraGrant, error) {
	q := url.Values{"issuer": {issuer}, "limit": {strconv.Itoa(t.pageSize)}, "offset": {strconv.Itoa(offset)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.adminURL+trustIssuersPath+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: build list request: %w", err)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: list request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("workloadidentity: list request: unexpected status %d", resp.StatusCode)
	}
	var page []hydraGrant
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<22)).Decode(&page); err != nil {
		return nil, fmt.Errorf("workloadidentity: decode grant list: %w", err)
	}
	return page, nil
}

// Revoke deletes a grant. A grant Hydra no longer knows is already revoked.
func (t *HydraTrust) Revoke(ctx context.Context, grantID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.adminURL+trustIssuersPath+"/"+url.PathEscape(grantID), nil)
	if err != nil {
		return fmt.Errorf("workloadidentity: build revoke request: %w", err)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("workloadidentity: revoke request: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("workloadidentity: revoke request: unexpected status %d", resp.StatusCode)
}
