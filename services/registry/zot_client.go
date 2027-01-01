package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ZotClientSubject is the `sub` of tokens registry-admin signs for itself. It is
// not a principal: these tokens are only ever presented to zot, and only after
// CheckPermission allowed the operation (design 4章).
const ZotClientSubject = "registry-admin"

// zotRequestTimeout bounds one call to zot so a stalled registry cannot pin a
// goroutine per gRPC request. It is shorter than the 30 seconds a client waits for, so that
// the reason and the trace id of the failure still reach it.
const zotRequestTimeout = 20 * time.Second

// zotPageSize is the `n` of the catalog and tag-list calls.
const zotPageSize = 1000

// maxZotResponseBytes bounds a catalog/tag page read into memory.
const maxZotResponseBytes = 8 << 20

var (
	// ErrInvalidName reports a project id, repository or tag that is not a valid
	// OCI name. It is raised before any request, so it can never reach zot.
	ErrInvalidName = errors.New("registry: invalid name")
	// ErrRepositoryNotFound means zot has no such repository or tag.
	ErrRepositoryNotFound = errors.New("registry: repository or tag not found")
	// ErrZotUnavailable means zot could not be reached or answered unexpectedly.
	// Its detail is for logs; callers must not echo it to tenants.
	ErrZotUnavailable = errors.New("registry: zot unavailable")
)

const (
	// zotErrorCodeHeader is a synthetic response header doAccepting sets when a
	// 400 body carries a registry error code the caller needs to tell apart.
	zotErrorCodeHeader = "X-Minerva-Zot-Error-Code"
	zotCodeNameUnknown = "NAME_UNKNOWN"
)

// tagPattern is the OCI distribution tag grammar.
var tagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// tokenSigner signs the short-lived bearer tokens zot accepts (*TokenIssuer).
type tokenSigner interface {
	Issue(subject string, access []Access) (SignedToken, error)
}

// ZotClient manages repositories in zot over the Docker Registry v2 API. It
// holds no zot credentials: every call carries a token it signs itself, scoped
// to exactly the operation (design 4章).
type ZotClient struct {
	baseURL *url.URL
	signer  tokenSigner
	http    *http.Client
}

// NewZotClient validates baseURL (e.g. http://zot.registry.svc:5000). A nil hc
// uses a client with a request timeout.
func NewZotClient(baseURL string, signer tokenSigner, hc *http.Client) (*ZotClient, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("registry: zot base url %q must be an http(s) url with a host", baseURL)
	}
	if signer == nil {
		return nil, errors.New("registry: zot client needs a token signer")
	}
	if hc == nil {
		hc = &http.Client{Timeout: zotRequestTimeout}
	}
	return &ZotClient{baseURL: u, signer: signer, http: hc}, nil
}

// ListRepositories returns the project's repository names (without the
// `<project_id>/` prefix), sorted. The catalog is read from its start and
// stopped once it passes the project's prefix. zot honours `last` only when it
// names an existing repository (anything else yields an empty page), so the
// cursor can never be synthesised to skip ahead to the prefix.
func (c *ZotClient) ListRepositories(ctx context.Context, projectID string) ([]string, error) {
	if !projectIDPattern.MatchString(projectID) {
		return nil, fmt.Errorf("%w: project id must be a lowercase uuid", ErrInvalidName)
	}
	prefix := projectID + "/"
	last := ""
	var repos []string
	for {
		var page struct {
			Repositories []string `json:"repositories"`
		}
		q := url.Values{"n": {fmt.Sprint(zotPageSize)}}
		if last != "" {
			q.Set("last", last)
		}
		more, err := c.getJSON(ctx, "/v2/_catalog", q, []Access{{Type: scopeTypeRepository, Name: "", Actions: []string{ActionPull}}}, &page)
		if err != nil {
			return nil, err
		}
		pastPrefix := false
		for _, name := range page.Repositories {
			switch {
			case strings.HasPrefix(name, prefix):
				repos = append(repos, strings.TrimPrefix(name, prefix))
			case name > prefix:
				pastPrefix = true
			}
		}
		if pastPrefix || !more || len(page.Repositories) == 0 {
			break
		}
		last = page.Repositories[len(page.Repositories)-1]
	}
	sort.Strings(repos)
	return c.withoutEmptyRepositories(ctx, projectID, repos)
}

// withoutEmptyRepositories drops repositories that have no tag left. zot keeps
// a repository in its catalog after its last tag is deleted until garbage
// collection runs, so a deleted repository would otherwise stay listed.
func (c *ZotClient) withoutEmptyRepositories(ctx context.Context, projectID string, repos []string) ([]string, error) {
	kept := make([]string, 0, len(repos))
	for _, repository := range repos {
		tags, err := c.ListTags(ctx, projectID, repository)
		switch {
		case errors.Is(err, ErrRepositoryNotFound):
			continue
		case err != nil:
			return nil, err
		case len(tags) == 0:
			continue
		}
		kept = append(kept, repository)
	}
	return kept, nil
}

// ListAllRepositories returns every repository name in the catalog, including
// the `<project_id>/` prefix, in catalog order. It is for the usage scan, which
// needs all Projects at once; tenant-facing calls use ListRepositories.
func (c *ZotClient) ListAllRepositories(ctx context.Context) ([]string, error) {
	var repos []string
	last := ""
	for {
		var page struct {
			Repositories []string `json:"repositories"`
		}
		q := url.Values{"n": {fmt.Sprint(zotPageSize)}}
		if last != "" {
			q.Set("last", last)
		}
		more, err := c.getJSON(ctx, "/v2/_catalog", q, []Access{{Type: scopeTypeRepository, Name: "", Actions: []string{ActionPull}}}, &page)
		if err != nil {
			return nil, err
		}
		repos = append(repos, page.Repositories...)
		if !more || len(page.Repositories) == 0 {
			return repos, nil
		}
		last = page.Repositories[len(page.Repositories)-1]
	}
}

// ListTags returns the repository's tags in zot's order.
func (c *ZotClient) ListTags(ctx context.Context, projectID, repository string) ([]string, error) {
	if err := checkName(projectID, repository); err != nil {
		return nil, err
	}
	name := projectID + "/" + repository
	var tags []string
	last := ""
	for {
		var page struct {
			Tags []string `json:"tags"`
		}
		q := url.Values{"n": {fmt.Sprint(zotPageSize)}}
		if last != "" {
			q.Set("last", last)
		}
		more, err := c.getJSON(ctx, "/v2/"+name+"/tags/list", q, []Access{{Type: scopeTypeRepository, Name: name, Actions: []string{ActionPull}}}, &page)
		if err != nil {
			return nil, err
		}
		tags = append(tags, page.Tags...)
		if !more || len(page.Tags) == 0 {
			return tags, nil
		}
		last = page.Tags[len(page.Tags)-1]
	}
}

// DeleteTag removes one tag. The caller must already have passed
// CheckPermission(registry.repositories.delete).
func (c *ZotClient) DeleteTag(ctx context.Context, projectID, repository, tag string) error {
	if err := checkName(projectID, repository); err != nil {
		return err
	}
	if !tagPattern.MatchString(tag) {
		return fmt.Errorf("%w: bad tag", ErrInvalidName)
	}
	name := projectID + "/" + repository
	status, header, err := c.do(ctx, http.MethodDelete, "/v2/"+name+"/manifests/"+tag, nil,
		[]Access{{Type: scopeTypeRepository, Name: name, Actions: []string{"delete"}}}, nil)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusAccepted, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrRepositoryNotFound
	case http.StatusBadRequest:
		// zot answers an unknown repository with 400 NAME_UNKNOWN, not the 404 the
		// distribution spec asks for.
		if header.Get(zotErrorCodeHeader) == zotCodeNameUnknown {
			return ErrRepositoryNotFound
		}
		return fmt.Errorf("%w: delete tag answered %d", ErrZotUnavailable, status)
	default:
		return fmt.Errorf("%w: delete tag answered %d", ErrZotUnavailable, status)
	}
}

// TagDigest resolves a tag to the digest zot reports for its manifest, which is
// what a Build's image reference pins. An unknown tag or repository is
// ErrRepositoryNotFound; a manifest without the header is ErrZotUnavailable,
// since "no digest" must not read as "nothing to protect".
func (c *ZotClient) TagDigest(ctx context.Context, projectID, repository, tag string) (string, error) {
	if err := checkName(projectID, repository); err != nil {
		return "", err
	}
	if !tagPattern.MatchString(tag) {
		return "", fmt.Errorf("%w: bad tag", ErrInvalidName)
	}
	name := projectID + "/" + repository
	status, header, err := c.doAccepting(ctx, http.MethodGet, "/v2/"+name+"/manifests/"+tag, nil,
		[]Access{{Type: scopeTypeRepository, Name: name, Actions: []string{ActionPull}}}, manifestAccept, nil)
	if err != nil {
		return "", err
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", ErrRepositoryNotFound
	case http.StatusBadRequest:
		if header.Get(zotErrorCodeHeader) == zotCodeNameUnknown {
			return "", ErrRepositoryNotFound
		}
		return "", fmt.Errorf("%w: tag digest answered %d", ErrZotUnavailable, status)
	default:
		return "", fmt.Errorf("%w: tag digest answered %d", ErrZotUnavailable, status)
	}
	digest := header.Get("Docker-Content-Digest")
	if !digestPattern.MatchString(digest) {
		return "", fmt.Errorf("%w: manifest answered without a usable digest", ErrZotUnavailable)
	}
	return digest, nil
}

// DeleteRepository removes every tag of the repository and returns how many it
// deleted. zot has no repository-delete call; manifests no tag points to are
// left for zot's garbage collector. A tag that vanishes mid-way is skipped, so
// a retry after a partial failure finishes the job.
func (c *ZotClient) DeleteRepository(ctx context.Context, projectID, repository string) (int, error) {
	tags, err := c.ListTags(ctx, projectID, repository)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, tag := range tags {
		err := c.DeleteTag(ctx, projectID, repository, tag)
		switch {
		case err == nil:
			deleted++
		case errors.Is(err, ErrRepositoryNotFound):
		default:
			return deleted, err
		}
	}
	return deleted, nil
}

func checkName(projectID, repository string) error {
	if err := validateRepositoryName(projectID, repository); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidName, err)
	}
	return nil
}

// getJSON reports whether the response advertised a next page (a Link header
// with rel="next", the Docker Registry v2 pagination contract).
func (c *ZotClient) getJSON(ctx context.Context, path string, query url.Values, access []Access, out any) (bool, error) {
	status, header, err := c.do(ctx, http.MethodGet, path, query, access, out)
	if err != nil {
		return false, err
	}
	switch status {
	case http.StatusOK:
		return strings.Contains(header.Get("Link"), `rel="next"`), nil
	case http.StatusNotFound:
		return false, ErrRepositoryNotFound
	default:
		return false, fmt.Errorf("%w: %s answered %d", ErrZotUnavailable, path, status)
	}
}

// do signs a token for access, sends the request and, when out is non-nil and
// the answer is 200, decodes the JSON body into it.
func (c *ZotClient) do(ctx context.Context, method, path string, query url.Values, access []Access, out any) (int, http.Header, error) {
	return c.doAccepting(ctx, method, path, query, access, "", out)
}

// doAccepting is do with an Accept header, which manifest reads need to get the
// OCI/Docker manifest media types rather than zot's default.
func (c *ZotClient) doAccepting(ctx context.Context, method, path string, query url.Values, access []Access, accept string, out any) (int, http.Header, error) {
	signed, err := c.signer.Issue(ZotClientSubject, access)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: sign token: %w", ErrZotUnavailable, err)
	}
	u := *c.baseURL
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: build request: %w", ErrZotUnavailable, err)
	}
	req.Header.Set("Authorization", "Bearer "+signed.Token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrZotUnavailable, err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxZotResponseBytes)).Decode(out); err != nil {
			return 0, nil, fmt.Errorf("%w: decode %s: %w", ErrZotUnavailable, path, err)
		}
		return resp.StatusCode, resp.Header, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxZotResponseBytes))
	if resp.StatusCode == http.StatusBadRequest && bytes.Contains(body, []byte(`"NAME_UNKNOWN"`)) {
		resp.Header.Set(zotErrorCodeHeader, zotCodeNameUnknown)
	}
	return resp.StatusCode, resp.Header, nil
}
