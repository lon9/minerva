package rbac_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// permissionKeyPattern is <service>.<resource>.<verb>. The resource is one
// lower-case word; a verb of two words is camelCase (useInternet).
var permissionKeyPattern = regexp.MustCompile(`^[a-z]+\.[a-z]+\.[a-z]+([A-Z][a-z]+)*$`)

// uncountableResources have no plural.
var uncountableResources = []string{"data", "usage"}

// replacedVerbs are spelled read, create, update or delete.
var replacedVerbs = []string{"get", "list", "add", "remove", "manage", "trigger"}

// dataWriteKeys keep "write": the action is putting content, for which create
// and update are not told apart (ADR-0051, docker push).
var dataWriteKeys = []string{"storage.data.write", "storage.objects.write", "workspace.files.write", "registry.repositories.write"}

// TestPermissionKeys_FollowOneShape holds every service's permission_key to the
// shape docs/design/iam-service-design.md 9.1 describes. It parses the
// declarations, so it does not import the services.
func TestPermissionKeys_FollowOneShape(t *testing.T) {
	keys := declaredPermissionKeys(t)
	if len(keys) < 100 {
		t.Fatalf("found %d permission keys, want every service's: the search no longer sees them", len(keys))
	}
	declaredIn := map[string]string{}
	for _, k := range keys {
		if other, dup := declaredIn[k.value]; dup {
			t.Errorf("%s: %q is also declared in %s", k.file, k.value, other)
		}
		declaredIn[k.value] = k.file
		if problem := permissionKeyProblem(k.value); problem != "" {
			t.Errorf("%s: %q %s", k.file, k.value, problem)
		}
	}
}

func permissionKeyProblem(key string) string {
	if !permissionKeyPattern.MatchString(key) {
		return "is not <service>.<resource>.<verb>"
	}
	parts := strings.Split(key, ".")
	resource, verb := parts[1], parts[2]
	switch {
	case !strings.HasSuffix(resource, "s") && !slices.Contains(uncountableResources, resource):
		return "names its resource in the singular"
	case slices.Contains(replacedVerbs, verb):
		return "uses a verb other than read, create, update or delete for one of them"
	case verb == "write" && !slices.Contains(dataWriteKeys, key):
		return "uses write for something other than content"
	}
	return ""
}

// dottedName finds a name of three parts or more in the source. Role names look the
// same and are told apart by their last word.
var (
	dottedName   = regexp.MustCompile(`"([a-z]+)\.([A-Za-z_.-]+)\.([A-Za-z_-]+)"`)
	roleNameNoun = regexp.MustCompile(`^(reader|writer|admin|operator|publisher|puller|reviewer|tagCleaner)$`)
)

// TestAuditActions_FollowThePermissionKeyShape: a refused call is recorded under
// the permission_key it lacked (pkg/permcheck) and a successful one under its
// audit action, so one spelling lets a filter on action find both.
func TestAuditActions_FollowThePermissionKeyShape(t *testing.T) {
	services, err := filepath.Glob("../../services/*")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, dir := range services {
		service := filepath.Base(dir)
		for _, file := range sourceFiles(t, dir) {
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range dottedName.FindAllStringSubmatch(string(content), -1) {
				if m[1] != service || roleNameNoun.MatchString(m[3]) || m[3] == "dev" {
					continue
				}
				found++
				name := strings.Trim(m[0], `"`)
				if problem := permissionKeyProblem(name); problem != "" {
					t.Errorf("%s: %q %s", file, name, problem)
				}
			}
		}
	}
	if found < 200 {
		t.Fatalf("found %d names, want every service's: the search no longer sees them", found)
	}
}

func sourceFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

type declaredKey struct{ file, value string }

func declaredPermissionKeys(t *testing.T) []declaredKey {
	t.Helper()
	var files []string
	for _, pattern := range []string{"../../services/*/permissions.go", "../../services/*/*/permissions.go"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, matches...)
	}
	var keys []declaredKey
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok || len(spec.Values) != 1 || !strings.HasPrefix(spec.Names[0].Name, "Permission") {
				return true
			}
			if lit, ok := spec.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				keys = append(keys, declaredKey{file: file, value: value})
			}
			return true
		})
	}
	return keys
}
