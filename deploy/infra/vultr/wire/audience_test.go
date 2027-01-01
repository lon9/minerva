package wire_test

import (
	"os/exec"
	"strings"
	"testing"
)

// ADR-0147: each workload cluster trusts an audience of its own, so a token the Platform sends to
// one cluster is not accepted by another. The charts render <prefix>-<cluster id> and mount it at
// /var/run/secrets/minerva-workload/<cluster id>/token (deploy/helm/internal/tokenassert).

func runWire(t *testing.T, script string) string {
	t.Helper()
	mustRead(t, "wire.sh")
	mustRead(t, "lib.sh")
	out, err := exec.Command("bash", "-c", ". ./wire.sh\n"+script).Output()
	if err != nil {
		stderr := ""
		if exit, ok := err.(*exec.ExitError); ok {
			stderr = string(exit.Stderr)
		}
		t.Fatalf("%v\n%s%s", err, out, stderr)
	}
	return string(out)
}

func TestTrustStepGivesEachWorkloadClusterOnlyItsOwnAudience(t *testing.T) {
	// Arrange: no Platform or node is reached; what each node would be given is printed.
	script := `issuer_of() { echo https://platform.test; }
ca_data() { echo Q0E=; }
wait_apiserver() { :; }
ssh_node() {
  case "$2" in
    *"sudo cat "*) ;;
    *"grep -c"*) echo 1 ;;
    *"cat > "*) sed "s/^/$1|/" ;;
  esac
}
PD=mc.example.com IDS="w1 w2" AUDIENCE_PREFIX=minerva-workload-api
step_trust`

	// Act
	written := runWire(t, script)

	// Assert
	audiences := map[string][]string{}
	inAudiences := map[string]bool{}
	for _, line := range strings.Split(written, "\n") {
		id, text, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		text = strings.TrimSpace(text)
		switch {
		case text == "audiences:":
			inAudiences[id] = true
		case inAudiences[id] && strings.HasPrefix(text, "- "):
			audiences[id] = append(audiences[id], strings.TrimPrefix(text, "- "))
		default:
			inAudiences[id] = false
		}
	}
	for _, id := range []string{"w1", "w2"} {
		if got := strings.Join(audiences[id], ","); got != "minerva-workload-api-"+id {
			t.Errorf("%s trusts %q, want only minerva-workload-api-%s\n%s", id, got, id, written)
		}
	}
}

func TestSecretsStepPointsEachKubeconfigAtItsOwnClustersToken(t *testing.T) {
	// Arrange: print the token file of every kubeconfig that would be stored for a release.
	script := `ca_data() { echo Q0E=; }
apply_created() {
  local arg f
  for arg in "$@"; do
    case "$arg" in
      --from-file=*.kubeconfig=*)
        f=${arg#--from-file=}
        echo "${f%%=*} $(sed -n 's/^ *tokenFile: //p' "${f#*=}")"
        ;;
    esac
  done
}
PD=mc.example.com IDS="w1 w2"
step_secrets`

	// Act
	out := strings.Split(strings.TrimSpace(runWire(t, script)), "\n")

	// Assert
	if len(out) < 2 {
		t.Fatalf("no kubeconfig was stored: %q", out)
	}
	for _, line := range out {
		file, token, _ := strings.Cut(line, " ")
		id := strings.TrimSuffix(file, ".kubeconfig")
		if want := "/var/run/secrets/minerva-workload/" + id + "/token"; token != want {
			t.Errorf("%s reads %q, want %q", file, token, want)
		}
	}
}
