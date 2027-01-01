package autoscaling_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type rule struct {
	ID         int    `json:"id"`
	Protocol   string `json:"protocol"`
	Subnet     string `json:"subnet"`
	SubnetSize int    `json:"subnet_size"`
	Port       string `json:"port"`
	Notes      string `json:"notes"`
}

type instance struct {
	ID              string `json:"id"`
	MainIP          string `json:"main_ip"`
	FirewallGroupID string `json:"firewall_group_id"`
}

// vultrAPI is the part of the Vultr API that admit.sh calls.
type vultrAPI struct {
	mu        sync.Mutex
	instances []instance
	rules     []rule
	nextID    int
	listFails bool
}

func (a *vultrAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer test-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	body, _ := io.ReadAll(r.Body)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v2/instances":
		if a.listFails || r.URL.Query().Get("tag") != "capvultr:cluster:w1" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		reply(map[string]any{"instances": a.instances})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/v2/instances/"):
		var patch instance
		_ = json.Unmarshal(body, &patch)
		for i := range a.instances {
			if strings.HasSuffix(r.URL.Path, a.instances[i].ID) {
				a.instances[i].FirewallGroupID = patch.FirewallGroupID
			}
		}
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodGet && r.URL.Path == "/v2/firewalls/fw-1/rules":
		reply(map[string]any{"firewall_rules": a.rules})
	case r.Method == http.MethodPost && r.URL.Path == "/v2/firewalls/fw-1/rules":
		var added rule
		_ = json.Unmarshal(body, &added)
		a.nextID++
		added.ID = a.nextID
		a.rules = append(a.rules, added)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v2/firewalls/fw-1/rules/"):
		id, _ := strconv.Atoi(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		a.rules = slices.DeleteFunc(a.rules, func(x rule) bool { return x.ID == id })
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (a *vultrAPI) admitted() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var got []string
	for _, r := range a.rules {
		got = append(got, r.Subnet+"/"+strconv.Itoa(r.SubnetSize)+" "+r.Protocol+"/"+r.Port)
	}
	slices.Sort(got)
	return got
}

func admit(t *testing.T, api *vultrAPI) ([]byte, error) {
	t.Helper()
	for _, tool := range []string{"curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	server := httptest.NewServer(api)
	defer server.Close()
	command := exec.Command("bash", "admit.sh", "w1")
	command.Env = append(os.Environ(), "VULTR_API_URL="+server.URL, "VULTR_API_KEY=test-key",
		"FIREWALL_GROUP_ID=fw-1", "SERVER_IP=192.0.2.1")
	return command.CombinedOutput()
}

func between(ips ...string) []string {
	var want []string
	for _, ip := range ips {
		for _, port := range []string{"tcp/10250", "tcp/4240", "tcp/6443", "udp/8472"} {
			want = append(want, ip+"/32 "+port)
		}
	}
	slices.Sort(want)
	return want
}

func TestAdmit_ANewNodeGetsTheGroupAndTheNodePorts(t *testing.T) {
	// Arrange: one node with its address, one still waiting for it.
	api := &vultrAPI{instances: []instance{{ID: "a", MainIP: "192.0.2.10"}, {ID: "b", MainIP: "0.0.0.0"}}}

	// Act
	out, err := admit(t, api)

	// Assert
	if err != nil {
		t.Fatalf("admit.sh: %v\n%s", err, out)
	}
	for _, i := range api.instances {
		if i.FirewallGroupID != "fw-1" {
			t.Errorf("instance %s: group %q, want fw-1", i.ID, i.FirewallGroupID)
		}
	}
	if want := between("192.0.2.1", "192.0.2.10"); !slices.Equal(api.admitted(), want) {
		t.Errorf("rules = %v, want %v", api.admitted(), want)
	}
}

func TestAdmit_RunningAgainAddsNothingAndKeepsOtherRules(t *testing.T) {
	other := rule{ID: 100, Protocol: "tcp", Subnet: "198.51.100.1", SubnetSize: 32, Port: "22", Notes: "admin"}
	api := &vultrAPI{instances: []instance{{ID: "a", MainIP: "192.0.2.10"}}, rules: []rule{other}}
	for range 2 {
		if out, err := admit(t, api); err != nil {
			t.Fatalf("admit.sh: %v\n%s", err, out)
		}
	}
	want := append(between("192.0.2.1", "192.0.2.10"), "198.51.100.1/32 tcp/22")
	slices.Sort(want)
	if !slices.Equal(api.admitted(), want) {
		t.Errorf("rules = %v, want %v", api.admitted(), want)
	}
}

func TestAdmit_TheRulesGoWithTheLastNode(t *testing.T) {
	api := &vultrAPI{instances: []instance{{ID: "a", MainIP: "192.0.2.10"}}}
	if out, err := admit(t, api); err != nil {
		t.Fatalf("admit.sh: %v\n%s", err, out)
	}
	api.instances = nil

	if out, err := admit(t, api); err != nil {
		t.Fatalf("admit.sh: %v\n%s", err, out)
	}

	if got := api.admitted(); len(got) != 0 {
		t.Errorf("rules = %v, want none", got)
	}
}

func TestAdmit_RemovesNothingWhenTheInstancesCannotBeListed(t *testing.T) {
	api := &vultrAPI{instances: []instance{{ID: "a", MainIP: "192.0.2.10"}}}
	if out, err := admit(t, api); err != nil {
		t.Fatalf("admit.sh: %v\n%s", err, out)
	}
	api.listFails = true

	out, err := admit(t, api)

	if err == nil {
		t.Errorf("admit.sh succeeded:\n%s", out)
	}
	if want := between("192.0.2.1", "192.0.2.10"); !slices.Equal(api.admitted(), want) {
		t.Errorf("rules = %v, want %v", api.admitted(), want)
	}
}
