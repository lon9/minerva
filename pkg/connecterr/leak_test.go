package connecterr_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// internalDetail matches an Internal error whose client-visible message is the
// underlying error's text (ARCH-L18).
var internalDetail = regexp.MustCompile(`Code(Internal|Unknown), (err\.Error\(\)|fmt\.|err\))|Cause\(connect\.Code(Internal|Unknown)`)

// toPlatformCallers lists files whose error text only reaches another Control
// Plane service, which hides it again before answering a user.
var toPlatformCallers = map[string]bool{
	"../../pkg/svcoperator/role_grant.go": true, // OnProjectServiceEnabled, called by Project Service only
}

func TestNoServiceSendsInternalErrorTextToTheClient(t *testing.T) {
	for _, root := range []string{"../../services", "../../pkg", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || toPlatformCallers[path] || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(src), "\n") {
				if internalDetail.MatchString(line) {
					t.Errorf("%s:%d sends an internal error's text; use connecterr.Internal", path, i+1)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
