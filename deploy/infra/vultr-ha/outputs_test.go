package vultrha_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const apiKey = "test-api-key"

// runOutputs runs outputs.sh with a stub tofu and curl; management is the API's answer for that load balancer.
func runOutputs(t *testing.T, management string) (stdout, stderr, curlArgs string, err error) {
	t.Helper()
	if _, err := os.ReadFile("outputs.sh"); err != nil { // so that the test cache sees edits
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write("tofu", `#!/bin/sh
echo '{"layout":{"value":"combined"},"servers":{"value":[{"name":"n1","private_ip":"10.0.0.3"},{"name":"n2","private_ip":"10.0.0.4"}]},
"load_balancer_ids":{"value":{"management":"lb-m","tenant":"lb-t"}}}'
`)
	write("management.json", management)
	write("tenant.json", `{"load_balancer":{"ipv4":"198.51.100.31","node_ips":{"private":{"v4":["10.0.0.9"],"v6":[]}}}}`)
	write("curl", `#!/bin/sh
echo "$*" >>`+dir+`/args
grep -q "Bearer `+apiKey+`" || exit 22
case "$*" in *lb-m) cat `+dir+`/management.json ;; *lb-t) cat `+dir+`/tenant.json ;; *) exit 22 ;; esac
`)
	cmd := exec.Command("bash", "./outputs.sh")
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "VULTR_API_KEY="+apiKey)
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	return out.String(), errs.String(), string(args), err
}

func TestOutputsAddTheLoadBalancersPrivateAddresses(t *testing.T) {
	// Act
	out, errs, args, err := runOutputs(t, `{"load_balancer":{"ipv4":"198.51.100.30","node_ips":{"public":{"v4":["198.51.100.40"]},"private":{"v4":["10.0.0.7","10.0.0.8"]}}}}`)

	// Assert
	if err != nil {
		t.Fatalf("%v\n%s", err, errs)
	}
	var got struct {
		Layout        struct{ Value string }
		LoadBalancers struct {
			Value map[string][]string
		} `json:"load_balancers"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Layout.Value != "combined" {
		t.Error("tofu's own outputs must stay")
	}
	if m := got.LoadBalancers.Value["management"]; !slices.Equal(m, []string{"10.0.0.7/32", "10.0.0.8/32"}) {
		t.Errorf("management = %v", m)
	}
	if m := got.LoadBalancers.Value["tenant"]; !slices.Equal(m, []string{"10.0.0.9/32"}) {
		t.Errorf("tenant = %v", m)
	}
	if strings.Contains(args, apiKey) {
		t.Errorf("the API key is in the process list: %s", args)
	}
}

func TestOutputsRefuseAnAnswerThatNamesNoLoadBalancerAddress(t *testing.T) {
	for name, body := range map[string]string{
		"still being made":        `{"load_balancer":{"ipv4":"","node_ips":{}}}`,
		"public addresses only":   `{"load_balancer":{"node_ips":{"public":{"v4":["198.51.100.40"]}}}}`,
		"a node's own address":    `{"load_balancer":{"node_ips":{"private":{"v4":["10.0.0.3"]}}}}`,
		"an address off the VPC":  `{"load_balancer":{"node_ips":{"private":{"v4":["192.0.2.1"]}}}}`,
		"an answer of other form": `{"load_balancer":{"nodes":["10.0.0.7"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			out, _, _, err := runOutputs(t, body)
			if err == nil || out != "" {
				t.Errorf("accepted: %v\n%s", err, out)
			}
		})
	}
}
