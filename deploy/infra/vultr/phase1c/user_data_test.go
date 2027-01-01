package phase1c_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The snapshot is checked with what an autoscaled worker gets, without the k3s join.
func TestUserData_HoldsTheWorkersFilesAndCommands(t *testing.T) {
	// Act
	cmd := exec.Command("python3", "user_data.py", "../autoscaling/workers.yaml.tmpl")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if !strings.HasPrefix(string(out), "#cloud-config\n") {
		t.Fatalf("not a cloud-config:\n%s", out)
	}
	var got struct {
		WriteFiles []struct {
			Path     string `yaml:"path"`
			Encoding string `yaml:"encoding"`
		} `yaml:"write_files"`
		RunCmd [][]string `yaml:"runcmd"`
	}
	if err := yaml.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.WriteFiles) != 3 {
		t.Errorf("write_files = %d, want the template's 3", len(got.WriteFiles))
	}
	for _, f := range got.WriteFiles {
		if f.Encoding != "base64" {
			t.Errorf("%s: encoding = %q", f.Path, f.Encoding)
		}
	}
	// One script with set -e, so that cloud-init status reports a failed command; ufw goes off
	// last, as CAPVULTR appends it.
	if len(got.RunCmd) != 1 || len(got.RunCmd[0]) != 3 {
		t.Fatalf("runcmd = %v, want one sh -c script", got.RunCmd)
	}
	script := got.RunCmd[0][2]
	for _, want := range []string{"set -eu", "sysctl --system", "gvisor.tar.bz2", "provider-id=vultr://", "ufw disable"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	check := exec.Command("sh", "-n")
	check.Stdin = strings.NewReader(script)
	if msg, err := check.CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v\n%s", err, msg)
	}
}
