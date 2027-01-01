package caller_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every Platform / UsageSource / ServiceOperator service a cmd registers must
// sit on a connect.Server that carries a caller binding interceptor (ADR-0125,
// IMP-05), so a service added without one fails here rather than quietly
// accepting any trusted service. A connect v2 server applies its interceptors to
// every service registered on it, so the check follows the server variable of
// each registration back to the connect.NewServer call that made it.
func TestCmdHandlersCarryACallerBinding(t *testing.T) {
	register := regexp.MustCompile(`Register(\w*Platform\w*|UsageSource\w*|ServiceOperator\w*)Handler\((\w+),`)
	var checked int
	err := filepath.WalkDir("../../cmd", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(src)
		for _, m := range register.FindAllStringSubmatchIndex(text, -1) {
			service, server := text[m[2]:m[3]], text[m[4]:m[5]]
			checked++
			args, ok := serverInterceptors(text[:m[0]], server)
			if !ok {
				t.Errorf("%s: no connect.NewServer(...) found for %s, which serves %s", path, server, service)
				continue
			}
			if !strings.Contains(args, "BindingInterceptor(") {
				t.Errorf("%s: %s serves %s with no caller binding interceptor", path, server, service)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("found no Platform handler registration under cmd/; the pattern is stale")
	}
}

// serverInterceptors returns the argument text of the last
// "<server> := connect.NewServer(" call in text, the interceptors the server
// was built with.
func serverInterceptors(text, server string) (string, bool) {
	decl := regexp.MustCompile(`\b` + regexp.QuoteMeta(server) + ` :?= connect\.NewServer\(`)
	locs := decl.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return "", false
	}
	return callText(text, locs[len(locs)-1][1]), true
}

// callText returns the argument text of the call whose "(" ends at start.
func callText(text string, start int) string {
	depth := 1
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return text[start:i]
			}
		}
	}
	return text[start:]
}

// The public listener's mux must serve tenant services only: a Platform,
// UsageSource or ServiceOperator service is reached through the internal
// listener, behind its caller binding. A connect v2 server can hold several
// services and Mount exposes every one, so the check follows each server handed
// to a public mux back to what was registered on it.
func TestPublicMuxesServeNoInternalService(t *testing.T) {
	publicMux := regexp.MustCompile(`(?m)^[^/\n]*\b(?:newHTTPMux|newAPIMux|NewConnectServiceMux)\(([^)\n]*)\)`)
	register := regexp.MustCompile(`Register(\w+)Handler\((\w+),`)
	internal := regexp.MustCompile(`Platform|UsageSource|ServiceOperator`)
	var checked int
	err := filepath.WalkDir("../../cmd", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(src)
		for _, m := range publicMux.FindAllStringSubmatchIndex(text, -1) {
			if strings.HasPrefix(strings.TrimSpace(text[m[0]:m[1]]), "func ") {
				continue
			}
			before := register.FindAllStringSubmatch(text[:m[0]], -1)
			for _, arg := range strings.Split(text[m[2]:m[3]], ",") {
				arg = strings.TrimSpace(arg)
				// The registration nearest above the mux call is the one this
				// server variable holds there (a file reuses names across
				// listeners).
				for i := len(before) - 1; i >= 0; i-- {
					if before[i][2] != arg {
						continue
					}
					checked++
					if internal.MatchString(before[i][1]) {
						t.Errorf("%s: public mux serves %s through %s", path, before[i][1], arg)
					}
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("found no server handed to a public mux under cmd/; the pattern is stale")
	}
}
