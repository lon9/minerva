package verify_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
)

func loadedWith(in *installation, clusters map[string]string) verify.Loaded {
	loaded := verify.Loaded{}
	for _, s := range verify.Services {
		loaded[verify.Pod{Namespace: s.Namespace, Name: s.ServiceAccount + "-a"}] = clusters
	}
	return loaded
}

func checkLoaded(in *installation, loaded verify.Loaded, want map[string]string) error {
	return verify.CheckLoaded(context.Background(), in.kube(), verify.Services,
		func(context.Context) (verify.Loaded, error) { return loaded, nil }, want)
}

func TestCheckLoaded_EveryReplicaHoldsExactlyTheConnectionsWanted(t *testing.T) {
	want := map[string]string{"default": "aa", "w3": "bb"}
	in := healthy()

	if err := checkLoaded(in, loadedWith(in, want), want); err != nil {
		t.Errorf("CheckLoaded = %v, want nil", err)
	}
}

func TestCheckLoaded_AReplicaThatHoldsAnotherConnectionFails(t *testing.T) {
	want := map[string]string{"default": "aa", "w3": "bb"}
	tests := map[string]struct {
		held map[string]string
		msg  string
	}{
		"a cluster it does not know":     {map[string]string{"default": "aa"}, "w3"},
		"an old kubeconfig of a cluster": {map[string]string{"default": "aa", "w3": "old"}, "w3"},
		"a cluster that was removed":     {map[string]string{"default": "aa", "w3": "bb", "w4": "cc"}, "w4"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			in := healthy()
			loaded := loadedWith(in, want)
			loaded[appPod] = tc.held

			err := checkLoaded(in, loaded, want)

			if err == nil || !strings.Contains(err.Error(), "application-admin-a") || !strings.Contains(err.Error(), tc.msg) {
				t.Errorf("CheckLoaded = %v, want a failure naming application-admin-a and %s", err, tc.msg)
			}
		})
	}
}

func TestCheckLoaded_AReplicaWithNoSeriesFails(t *testing.T) {
	want := map[string]string{"w3": "bb"}
	in := healthy()
	loaded := loadedWith(in, want)
	delete(loaded, appPod)

	if err := checkLoaded(in, loaded, want); err == nil || !strings.Contains(err.Error(), "application-admin-a") {
		t.Errorf("CheckLoaded = %v", err)
	}
}

func TestCheckLoaded_NoMetricsIsAFailure(t *testing.T) {
	in := healthy()

	err := verify.CheckLoaded(context.Background(), in.kube(), verify.Services,
		func(context.Context) (verify.Loaded, error) { return nil, errors.New("prometheus is down") }, nil)

	if err == nil || !strings.Contains(err.Error(), "prometheus is down") {
		t.Errorf("CheckLoaded = %v", err)
	}
}

func TestFingerprint_IsTheSHA256OfTheFileAsKubeclientReadsIt(t *testing.T) {
	// sha256("abc")
	if got := verify.Fingerprint("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("Fingerprint = %s", got)
	}
}

func TestPrometheusLoaded_ReadsTheClusterAndFingerprintOfEachPod(t *testing.T) {
	body := `{"status":"success","data":{"result":[
	 {"metric":{"namespace":"application","pod":"a-1","cluster":"w3","fingerprint":"bb"},"value":[1,"0"]},
	 {"metric":{"namespace":"application","pod":"a-1","cluster":"default","fingerprint":"aa"},"value":[1,"1"]}]}}`
	var query string

	got, err := verify.PrometheusLoaded(proxied(t, 200, body, &query))(context.Background())

	if err != nil {
		t.Fatalf("PrometheusLoaded: %v", err)
	}
	pod := verify.Pod{Namespace: "application", Name: "a-1"}
	if len(got) != 1 || got[pod]["w3"] != "bb" || got[pod]["default"] != "aa" {
		t.Errorf("loaded = %v", got)
	}
	if !strings.Contains(query, "minerva_kube_cluster_reachable") {
		t.Errorf("query = %q", query)
	}
}
