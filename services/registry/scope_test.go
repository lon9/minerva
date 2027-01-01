package registry

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const testProjectID = "0f8fad5b-d9cb-469f-a165-70867728950e"

func TestParseScopeAcceptsWellFormedRepositoryScope(t *testing.T) {
	tests := []struct {
		name  string
		scope string
		want  Scope
	}{
		{"pull and push", "repository:" + testProjectID + "/app:pull,push",
			Scope{ProjectID: testProjectID, Repository: "app", Actions: []string{"pull", "push"}}},
		{"pull only", "repository:" + testProjectID + "/app:pull",
			Scope{ProjectID: testProjectID, Repository: "app", Actions: []string{"pull"}}},
		{"nested repository path", "repository:" + testProjectID + "/team/web-api:push",
			Scope{ProjectID: testProjectID, Repository: "team/web-api", Actions: []string{"push"}}},
		{"separators inside a component", "repository:" + testProjectID + "/my_app.v2--x:pull",
			Scope{ProjectID: testProjectID, Repository: "my_app.v2--x", Actions: []string{"pull"}}},
		{"duplicate actions collapse", "repository:" + testProjectID + "/app:pull,pull",
			Scope{ProjectID: testProjectID, Repository: "app", Actions: []string{"pull"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got, err := ParseScope(tt.scope)

			// Assert
			if err != nil {
				t.Fatalf("ParseScope(%q) error = %v", tt.scope, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseScope(%q) = %+v, want %+v", tt.scope, got, tt.want)
			}
		})
	}
}

func TestParseScopeRejectsTenantBoundaryEscapes(t *testing.T) {
	// Arrange: the <project_id>/ prefix is the authorization boundary, so every
	// way of forging, escaping or smuggling past it must be refused.
	tests := []struct {
		name  string
		scope string
	}{
		{"empty", ""},
		{"wrong type", "registry:catalog:*"},
		{"no actions", "repository:" + testProjectID + "/app:"},
		{"missing action section", "repository:" + testProjectID + "/app"},
		{"no repository name", "repository:" + testProjectID + ":pull"},
		{"project id not a uuid", "repository:acme/app:pull"},
		{"uppercase project id", "repository:0F8FAD5B-D9CB-469F-A165-70867728950E/app:pull"},
		{"dot-dot traversal", "repository:" + testProjectID + "/../" + testProjectID + "/app:pull"},
		{"dot-dot in the middle", "repository:" + testProjectID + "/a/../b:pull"},
		{"percent-encoded slash", "repository:" + testProjectID + "%2Fapp:pull"},
		{"percent-encoded in name", "repository:" + testProjectID + "/a%2F..%2Fb:pull"},
		{"uppercase repository", "repository:" + testProjectID + "/App:pull"},
		{"leading slash in repository", "repository:" + testProjectID + "//app:pull"},
		{"trailing slash", "repository:" + testProjectID + "/app/:pull"},
		{"empty component", "repository:" + testProjectID + "/a//b:pull"},
		{"leading separator", "repository:" + testProjectID + "/-app:pull"},
		{"prefix forgery via longer id", "repository:" + testProjectID + "0/app:pull"},
		{"wildcard action", "repository:" + testProjectID + "/app:*"},
		{"delete action", "repository:" + testProjectID + "/app:delete"},
		{"unknown action among valid", "repository:" + testProjectID + "/app:pull,admin"},
		{"whitespace", "repository:" + testProjectID + "/app :pull"},
		{"NUL byte", "repository:" + testProjectID + "/app\x00:pull"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got, err := ParseScope(tt.scope)

			// Assert
			if !errors.Is(err, ErrInvalidScope) {
				t.Fatalf("ParseScope(%q) = (%+v, %v), want ErrInvalidScope", tt.scope, got, err)
			}
		})
	}
}

func TestParseScopeRejectsRepositoryNamesOverTheOCILimit(t *testing.T) {
	// Arrange: the OCI name limit is 255 characters including the project prefix;
	// the name is copied into audit events, so it must be bounded.
	tooLong := strings.Repeat("a", 255-len(testProjectID)-1+1)
	atLimit := strings.Repeat("a", 255-len(testProjectID)-1)

	// Act
	_, errLong := ParseScope("repository:" + testProjectID + "/" + tooLong + ":pull")
	_, errLimit := ParseScope("repository:" + testProjectID + "/" + atLimit + ":pull")

	// Assert
	if !errors.Is(errLong, ErrInvalidScope) || errLimit != nil {
		t.Fatalf("over-limit err = %v, at-limit err = %v", errLong, errLimit)
	}
}
