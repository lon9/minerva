package registry

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInvalidScope reports a Docker token scope that is malformed or could cross
// the tenant boundary. The token endpoint answers it with empty actions
// (fail-closed, design 4章) rather than an error to the client.
var ErrInvalidScope = errors.New("registry: invalid scope")

// Actions a docker token may carry. delete is deliberately absent: deletion
// only goes through registry-admin's gRPC behind CheckPermission (design 4章).
const (
	ActionPull = "pull"
	ActionPush = "push"
)

const scopeTypeRepository = "repository"

// maxNameLength is the OCI limit for a whole repository name, project prefix included.
const maxNameLength = 255

var (
	// projectIDPattern is a lowercase UUID, the first repository path component
	// and so the authorization boundary (design 3章).
	projectIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// repoComponentPattern is the OCI distribution path-component grammar. It
	// excludes ".", "..", "%", uppercase and leading/trailing separators.
	repoComponentPattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
)

// Scope is a parsed `repository:<project_id>/<repo>:<actions>` token scope.
type Scope struct {
	ProjectID  string
	Repository string
	Actions    []string
}

// ParseScope validates a Docker token scope. It accepts only the exact
// grammar and refuses anything else, so a forged name can never be mistaken
// for another project's repository.
func ParseScope(raw string) (Scope, error) {
	parts := strings.Split(raw, ":")
	if len(parts) != 3 || parts[0] != scopeTypeRepository {
		return Scope{}, fmt.Errorf("%w: want repository:<project_id>/<repo>:<actions>", ErrInvalidScope)
	}
	projectID, repository, ok := strings.Cut(parts[1], "/")
	if !ok {
		return Scope{}, fmt.Errorf("%w: name must start with a lowercase project uuid and a repository", ErrInvalidScope)
	}
	if err := validateRepositoryName(projectID, repository); err != nil {
		return Scope{}, fmt.Errorf("%w: %s", ErrInvalidScope, err)
	}
	actions, err := parseActions(parts[2])
	if err != nil {
		return Scope{}, err
	}
	return Scope{ProjectID: projectID, Repository: repository, Actions: actions}, nil
}

func parseActions(raw string) ([]string, error) {
	var actions []string
	seen := map[string]bool{}
	for action := range strings.SplitSeq(raw, ",") {
		if action != ActionPull && action != ActionPush {
			return nil, fmt.Errorf("%w: unsupported action %q", ErrInvalidScope, action)
		}
		if !seen[action] {
			seen[action] = true
			actions = append(actions, action)
		}
	}
	return actions, nil
}

// validateRepositoryName checks a `<project_id>/<repository>` pair against the
// exact grammar the token scope uses, so every path that builds a zot URL or a
// token name from caller input shares one tenant-boundary check.
func validateRepositoryName(projectID, repository string) error {
	if !projectIDPattern.MatchString(projectID) {
		return errors.New("project id must be a lowercase uuid")
	}
	if len(projectID)+1+len(repository) > maxNameLength {
		return fmt.Errorf("name exceeds %d characters", maxNameLength)
	}
	if repository == "" {
		return errors.New("repository must not be empty")
	}
	for component := range strings.SplitSeq(repository, "/") {
		if !repoComponentPattern.MatchString(component) {
			return fmt.Errorf("bad repository component %q", component)
		}
	}
	return nil
}
