package stackvalues

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A service registered with an operator endpoint declares a permission catalog.
// Until bootstrap.sh pulls it, IAM does not know the service's permissions.
func TestBootstrapPullsEveryRegisteredCatalog(t *testing.T) {
	raw, err := os.ReadFile("../bootstrap.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(string(raw), "\\\n", " ")

	var pulled []string
	for _, m := range regexp.MustCompile(`init-catalog --service-name=([a-z]+)`).FindAllStringSubmatch(script, -1) {
		pulled = append(pulled, m[1])
	}
	for _, m := range regexp.MustCompile(`for svc in ([a-z ]+); do\s+wait_for_op "\$svc catalog"`).FindAllStringSubmatch(script, -1) {
		pulled = append(pulled, strings.Fields(m[1])...)
	}

	registered := regexp.MustCompile(`--service-name=([a-z-]+)[^\n]*--operator-endpoint=`).FindAllStringSubmatch(script, -1)
	if len(registered) == 0 {
		t.Fatal("no registration with an operator endpoint found")
	}
	for _, m := range registered {
		if !slices.Contains(pulled, m[1]) {
			t.Errorf("bootstrap.sh registers %q with an operator endpoint but never runs init-catalog for it", m[1])
		}
	}
}
