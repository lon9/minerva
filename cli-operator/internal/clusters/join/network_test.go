package join_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

type rule struct {
	From, To, Host, Protocol string
	Port                     int
}

func TestRun_TheHookGetsTheRulesAsJSON(t *testing.T) {
	f := newFixture(t)
	f.cfg.NetworkAdmission = clusterconfig.NetworkAdmission{Mode: clusterconfig.AdmissionHook, Hook: "/opt/open-network.sh"}
	f.opts.NetworkAdmitted = false

	result := f.run()

	if c := checkNamed(t, result, "network"); c.Status != preflight.StatusPass {
		t.Fatalf("network = %+v", c)
	}
	hook, stdin, ran := f.command("/opt/open-network.sh")
	if !ran || len(hook.Args) != 0 {
		t.Fatalf("hook = %+v", hook)
	}
	var got struct {
		ClusterID string `json:"clusterId"`
		Rules     []rule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(stdin), &got); err != nil {
		t.Fatalf("stdin %q: %v", stdin, err)
	}
	if got.ClusterID != "w3" {
		t.Errorf("clusterId = %q", got.ClusterID)
	}
	out := func(host string, port int) rule {
		return rule{From: "cluster:w3", To: "platform", Host: host, Port: port, Protocol: "tcp"}
	}
	want := []rule{
		out("api-platform.platform.test", 6443),
		out("workload.platform.test", 8002), out("hydra.platform.test", 8002), out("iam-authz.platform.test", 8002),
		out("otlp.platform.test", 8002), out("s3.platform.test", 8002),
		out("api.platform.test", 443), out("registry.platform.test", 443), out("s3.platform.test", 443),
		out("nats.platform.test", 4222),
		{From: "platform", To: "cluster:w3", Host: "w3.from-the-platform.test", Port: 6443, Protocol: "tcp"},
	}
	for _, r := range want {
		if !slices.Contains(got.Rules, r) {
			t.Errorf("rules lack %+v", r)
		}
	}
	if len(got.Rules) != len(want) {
		t.Errorf("rules = %+v, want %d", got.Rules, len(want))
	}
}

func TestRun_AHookThatFailsStopsTheJoin(t *testing.T) {
	f := newFixture(t)
	f.cfg.NetworkAdmission = clusterconfig.NetworkAdmission{Mode: clusterconfig.AdmissionHook, Hook: "/opt/open-network.sh"}
	f.fail["open-network.sh"] = errors.New("exit status 3")

	result := f.run()

	if c := checkNamed(t, result, "network"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "exit status 3") {
		t.Errorf("network = %+v", c)
	}
	if c := checkNamed(t, result, "mtls"); c.Status != preflight.StatusSkip {
		t.Errorf("mtls = %+v, want not run", c)
	}
}

func TestRun_ManualAdmission(t *testing.T) {
	cases := []struct {
		name     string
		admitted bool
		confirm  func(context.Context) (bool, error)
		want     preflight.Status
	}{
		{"flag", true, nil, preflight.StatusPass},
		{"confirmed", false, func(context.Context) (bool, error) { return true, nil }, preflight.StatusPass},
		{"declined", false, func(context.Context) (bool, error) { return false, nil }, preflight.StatusFail},
		{"nobody to ask", false, nil, preflight.StatusFail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.opts.NetworkAdmitted = tc.admitted
			f.deps.Confirm = tc.confirm

			result := f.run()

			if c := checkNamed(t, result, "network"); c.Status != tc.want {
				t.Errorf("network = %+v, want %s", c, tc.want)
			}
			// What to allow is shown whatever the answer.
			for _, want := range []string{"nats.platform.test", "4222", "w3.from-the-platform.test"} {
				if !strings.Contains(f.log.String(), want) {
					t.Errorf("log lacks %s:\n%s", want, f.log.String())
				}
			}
		})
	}
}
