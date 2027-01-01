package registry

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const otherProjectID = "99999999-9999-4999-8999-999999999999"

// fakeZot is a minimal zot: a catalog of repositories with tags, bearer
// verification against the issuer's public key, and a request log.
type fakeZot struct {
	pub  *ecdsa.PublicKey
	mu   sync.Mutex
	repo map[string][]string // repository name -> tags
	// forceStatus makes every authenticated request answer that status when non-zero.
	forceStatus int
	// manifests maps "<repository>@<reference>" (reference is a tag or digest)
	// to the manifest JSON served on GET /v2/<repository>/manifests/<reference>.
	manifests map[string]string
	// digests maps "<repository>@<tag>" to the Docker-Content-Digest zot answers with.
	digests    map[string]string
	requests   []string
	accessSeen []jwt.MapClaims
}

func newFakeZot(t *testing.T, pub *ecdsa.PublicKey, repos map[string][]string) (*fakeZot, *httptest.Server) {
	t.Helper()
	z := &fakeZot{pub: pub, repo: repos}
	srv := httptest.NewServer(z)
	t.Cleanup(srv.Close)
	return z, srv
}

func (z *fakeZot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.requests = append(z.requests, r.Method+" "+r.URL.RequestURI())
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return z.pub, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithTimeFunc(func() time.Time { return testNow })); err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	z.accessSeen = append(z.accessSeen, claims)
	if z.forceStatus != 0 {
		w.WriteHeader(z.forceStatus)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v2/_catalog":
		z.serveCatalog(w, r)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tags/list"):
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/"), "/tags/list")
		tags, ok := z.repo[name]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": name, "tags": tags})
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/manifests/"):
		name, ref, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
		body, ok := z.manifests[name+"@"+ref]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		if d, ok := z.digests[name+"@"+ref]; ok {
			w.Header().Set("Docker-Content-Digest", d)
		}
		_, _ = w.Write([]byte(body))
	case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/manifests/"):
		name, tag, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
		tags, known := z.repo[name]
		if !known {
			// Real zot answers 400 NAME_UNKNOWN here, not the 404 the spec asks for.
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"code":"NAME_UNKNOWN","message":"repository name not known to registry"}]}`))
			return
		}
		for i, existing := range tags {
			if existing == tag {
				z.repo[name] = append(append([]string{}, tags[:i]...), tags[i+1:]...)
				w.WriteHeader(http.StatusAccepted)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

// serveCatalogPageSize is small so every catalog test crosses a page boundary.
const serveCatalogPageSize = 2

// serveCatalog pages the sorted catalog by `last` like zot: `last` must name a
// repository that exists, otherwise the page is empty (a cursor that merely
// sorts between two repositories finds nothing).
func (z *fakeZot) serveCatalog(w http.ResponseWriter, r *http.Request) {
	names := make([]string, 0, len(z.repo))
	for name := range z.repo {
		names = append(names, name)
	}
	sort.Strings(names)
	last := r.URL.Query().Get("last")
	page := []string{}
	if last != "" {
		i := sort.SearchStrings(names, last)
		if i == len(names) || names[i] != last {
			names = nil
		} else {
			names = names[i+1:]
		}
	}
	for _, name := range names {
		if len(page) < serveCatalogPageSize {
			page = append(page, name)
		}
	}
	if len(page) == serveCatalogPageSize {
		w.Header().Set("Link", `</v2/_catalog?last=`+page[len(page)-1]+`>; rel="next"`)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"repositories": page})
}

func newTestZotClient(t *testing.T, repos map[string][]string) (*ZotClient, *fakeZot) {
	t.Helper()
	issuer, pub := newTestIssuer(t, 5*time.Minute)
	zot, srv := newFakeZot(t, pub, repos)
	client, err := NewZotClient(srv.URL, issuer, srv.Client())
	if err != nil {
		t.Fatalf("NewZotClient: %v", err)
	}
	return client, zot
}

func toStrings(v any) []string {
	var out []string
	for _, e := range v.([]any) {
		out = append(out, e.(string))
	}
	return out
}

func TestZotClientListRepositoriesReturnsOnlyTheProjectsRepositoriesWithoutPrefix(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{
		testProjectID + "/app":                       {"v1"},
		testProjectID + "/team/api":                  {"v1"},
		testProjectID + "/worker":                    {"v1"},
		otherProjectID + "/secret":                   {"v1"},
		"00000000-0000-4000-8000-000000000000/early": {"v1"},
	})

	// Act
	repos, err := client.ListRepositories(context.Background(), testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	want := []string{"app", "team/api", "worker"}
	if strings.Join(repos, ",") != strings.Join(want, ",") {
		t.Fatalf("repositories = %v, want %v (paging must continue past the first page)", repos, want)
	}
}

func TestZotClientListRepositoriesOmitsRepositoriesWithoutTags(t *testing.T) {
	// Arrange: zot keeps a repository in the catalog after its last tag is
	// deleted, until garbage collection removes it.
	client, _ := newTestZotClient(t, map[string][]string{
		testProjectID + "/app":     {"v1"},
		testProjectID + "/emptied": {},
	})

	// Act
	repos, err := client.ListRepositories(context.Background(), testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if strings.Join(repos, ",") != "app" {
		t.Fatalf("repositories = %v, want [app] (a repository with no tags is deleted)", repos)
	}
}

func TestZotClientListRepositoriesSignsACatalogPullTokenForTheAdminItself(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

	// Act
	if _, err := client.ListRepositories(context.Background(), testProjectID); err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}

	// Assert
	claims := zot.accessSeen[0]
	if claims["sub"] != ZotClientSubject {
		t.Fatalf("sub = %v, want %q", claims["sub"], ZotClientSubject)
	}
	access := claims["access"].([]any)[0].(map[string]any)
	if access["type"] != "repository" || access["name"] != "" || strings.Join(toStrings(access["actions"]), ",") != "pull" {
		t.Fatalf("access = %v, want repository \"\" pull", access)
	}
}

func TestZotClientListTagsReturnsTags(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1", "v2"}})

	// Act
	tags, err := client.ListTags(context.Background(), testProjectID, "app")

	// Assert
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if strings.Join(tags, ",") != "v1,v2" {
		t.Fatalf("tags = %v, want [v1 v2]", tags)
	}
}

func TestZotClientListTagsOfUnknownRepositoryIsNotFound(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{})

	// Act
	_, err := client.ListTags(context.Background(), testProjectID, "missing")

	// Assert
	if !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("err = %v, want ErrRepositoryNotFound", err)
	}
}

func TestZotClientDeleteTagSignsADeleteTokenForThatRepositoryOnly(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1", "v2"}})

	// Act
	err := client.DeleteTag(context.Background(), testProjectID, "app", "v1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if got := zot.repo[testProjectID+"/app"]; strings.Join(got, ",") != "v2" {
		t.Fatalf("remaining tags = %v, want [v2]", got)
	}
	access := zot.accessSeen[0]["access"].([]any)[0].(map[string]any)
	if access["name"] != testProjectID+"/app" || strings.Join(toStrings(access["actions"]), ",") != "delete" {
		t.Fatalf("access = %v, want only delete on %s/app", access, testProjectID)
	}
}

func TestZotClientDeleteTagOfUnknownTagIsNotFound(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

	// Act
	err := client.DeleteTag(context.Background(), testProjectID, "app", "nope")

	// Assert
	if !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("err = %v, want ErrRepositoryNotFound", err)
	}
}

func TestZotClientDeleteTagInARepositoryZotNeverSawIsNotFound(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

	// Act
	err := client.DeleteTag(context.Background(), testProjectID, "never-pushed", "v1")

	// Assert
	if !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("err = %v, want ErrRepositoryNotFound (zot answers 400 NAME_UNKNOWN)", err)
	}
}

func TestZotClientDeleteRepositoryDeletesEveryTagAndReportsTheCount(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1", "v2", "latest"}})

	// Act
	deleted, err := client.DeleteRepository(context.Background(), testProjectID, "app")

	// Assert
	if err != nil {
		t.Fatalf("DeleteRepository: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("deleted = %d, want 3", deleted)
	}
	if got := zot.repo[testProjectID+"/app"]; len(got) != 0 {
		t.Fatalf("remaining tags = %v, want none", got)
	}
}

func TestZotClientDeleteRepositoryOfUnknownRepositoryIsNotFound(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{})

	// Act
	_, err := client.DeleteRepository(context.Background(), testProjectID, "app")

	// Assert
	if !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("err = %v, want ErrRepositoryNotFound", err)
	}
}

func TestZotClientRejectsNamesThatCouldCrossTheTenantBoundaryBeforeAnyRequest(t *testing.T) {
	cases := map[string]struct{ project, repo, tag string }{
		"parent traversal":        {testProjectID, "../" + otherProjectID + "/secret", "v1"},
		"encoded slash":           {testProjectID, "a%2Fb", "v1"},
		"uppercase":               {testProjectID, "App", "v1"},
		"empty repository":        {testProjectID, "", "v1"},
		"malformed project id":    {"not-a-uuid", "app", "v1"},
		"tag with slash":          {testProjectID, "app", "v1/../x"},
		"tag starting with dash":  {testProjectID, "app", "-v1"},
		"empty tag":               {testProjectID, "app", ""},
		"tag with query metachar": {testProjectID, "app", "v1?x=1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

			// Act
			errTag := client.DeleteTag(context.Background(), c.project, c.repo, c.tag)

			// Assert
			if !errors.Is(errTag, ErrInvalidName) {
				t.Errorf("DeleteTag err = %v, want ErrInvalidName", errTag)
			}
			if len(zot.requests) != 0 {
				t.Errorf("zot saw requests %v, want none", zot.requests)
			}
		})
	}
}

func TestZotClientRejectsAnInvalidRepositoryNameForListTagsAndDeleteRepository(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

	// Act
	_, errTags := client.ListTags(context.Background(), testProjectID, "../x")
	_, errDelete := client.DeleteRepository(context.Background(), testProjectID, "A")
	_, errList := client.ListRepositories(context.Background(), "not-a-uuid")

	// Assert
	for name, err := range map[string]error{"ListTags": errTags, "DeleteRepository": errDelete, "ListRepositories": errList} {
		if !errors.Is(err, ErrInvalidName) {
			t.Errorf("%s err = %v, want ErrInvalidName", name, err)
		}
	}
	if len(zot.requests) != 0 {
		t.Errorf("zot saw requests %v, want none", zot.requests)
	}
}

func TestZotClientTurnsUnexpectedZotStatusesIntoErrZotUnavailable(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})
	zot.forceStatus = http.StatusInternalServerError

	// Act
	_, errList := client.ListRepositories(context.Background(), testProjectID)
	errDelete := client.DeleteTag(context.Background(), testProjectID, "app", "v1")

	// Assert
	if !errors.Is(errList, ErrZotUnavailable) || !errors.Is(errDelete, ErrZotUnavailable) {
		t.Fatalf("errs = %v / %v, want ErrZotUnavailable", errList, errDelete)
	}
}

func TestNewZotClientRejectsABadBaseURL(t *testing.T) {
	// Arrange
	issuer, _ := newTestIssuer(t, 5*time.Minute)

	// Act
	_, err := NewZotClient("not a url", issuer, nil)

	// Assert
	if err == nil {
		t.Fatal("NewZotClient accepted a base URL without a scheme and host")
	}
}

func TestZotClientTagDigestReadsTheDigestZotAnswersWith(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})
	zot.manifests = map[string]string{testProjectID + "/app@v1": `{}`}
	zot.digests = map[string]string{testProjectID + "/app@v1": "sha256:" + strings.Repeat("a", 64)}

	// Act
	digest, err := client.TagDigest(context.Background(), testProjectID, "app", "v1")

	// Assert
	if err != nil {
		t.Fatalf("TagDigest: %v", err)
	}
	if digest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatalf("digest = %q", digest)
	}
	access := zot.accessSeen[0]["access"].([]any)[0].(map[string]any)
	if strings.Join(toStrings(access["actions"]), ",") != "pull" {
		t.Fatalf("access = %v, want only pull", access)
	}
}

func TestZotClientTagDigestOfUnknownTagIsNotFound(t *testing.T) {
	client, _ := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

	_, err := client.TagDigest(context.Background(), testProjectID, "app", "nope")

	if !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("err = %v, want ErrRepositoryNotFound", err)
	}
}

func TestZotClientTagDigestWithoutADigestHeaderIsUnavailableSoNothingIsDeletedUnchecked(t *testing.T) {
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})
	zot.manifests = map[string]string{testProjectID + "/app@v1": `{}`}

	_, err := client.TagDigest(context.Background(), testProjectID, "app", "v1")

	if !errors.Is(err, ErrZotUnavailable) {
		t.Fatalf("err = %v, want ErrZotUnavailable", err)
	}
}
