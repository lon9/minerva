package verify_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	trustCheck       = "identity.trust"
	clusterToken     = "cluster-token-that-must-not-be-printed"
	clusterTokenUser = "system:serviceaccount:default:default"
)

func trusted(_ context.Context, _ string) (*iamv1.CheckClusterTokenTrustResponse, error) {
	return &iamv1.CheckClusterTokenTrustResponse{ClusterId: "w3", Subject: clusterTokenUser}, nil
}

// issueTokens makes a fake cluster issue token, and returns what was asked:
// "<namespace>/<account> <audiences>".
func issueTokens(kube *fake.Clientset, token string, err error) *[]string {
	var asked []string
	kube.PrependReactor("create", "serviceaccounts", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "token" {
			return false, nil, nil
		}
		create := action.(k8stesting.CreateActionImpl)
		request := create.GetObject().(*authenticationv1.TokenRequest)
		asked = append(asked, create.GetNamespace()+"/"+create.Name+" "+strings.Join(request.Spec.Audiences, ","))
		if err != nil {
			return true, nil, err
		}
		answer := request.DeepCopy()
		answer.Status.Token = token
		return true, answer, nil
	})
	return &asked
}

type trustRun struct {
	tokenErr error
	iam      func(context.Context, string) (*iamv1.CheckClusterTokenTrustResponse, error)
	issuer   string

	asked *[]string
	sent  []string
}

func (r *trustRun) run(opts verify.Options) preflight.Check {
	d := deps(healthy(), w3Joined)
	cluster := joined()
	d.Target = func() (verify.Target, error) {
		target, err := cluster.target()
		r.asked = issueTokens(target.Kube.(*fake.Clientset), clusterToken, r.tokenErr)
		if r.issuer != "" {
			target.Issuer = func(context.Context) (string, error) { return r.issuer, nil }
		}
		return target, err
	}
	d.ClusterTokenTrust = func(ctx context.Context, token string) (*iamv1.CheckClusterTokenTrustResponse, error) {
		r.sent = append(r.sent, token)
		return r.iam(ctx, token)
	}
	for _, c := range verify.Run(context.Background(), w3, opts, d).Checks {
		if c.Name == trustCheck {
			return c
		}
	}
	return preflight.Check{}
}

// The token is of an account with no rights anywhere, and of an audience that
// nothing but this check accepts.
func TestTrust_SendsIAMATokenOfTheClusterForThisCheckOnly(t *testing.T) {
	r := &trustRun{iam: trusted}

	check := r.run(quick)

	if check.Status != preflight.StatusPass || strings.Contains(check.Detail, clusterToken) {
		t.Fatalf("%s = %+v", trustCheck, check)
	}
	if want := []string{"default/default minerva-cluster-trust"}; !slices.Equal(*r.asked, want) {
		t.Errorf("tokens asked = %v, want %v", *r.asked, want)
	}
	if want := []string{clusterToken}; !slices.Equal(r.sent, want) {
		t.Errorf("sent = %v", r.sent)
	}
}

func TestTrust_Fails(t *testing.T) {
	for name, tc := range map[string]struct {
		run  *trustRun
		want string
	}{
		"IAM refuses the token": {&trustRun{iam: func(context.Context, string) (*iamv1.CheckClusterTokenTrustResponse, error) {
			return nil, errors.New("failed_precondition: unknown issuer")
		}}, "unknown issuer"},
		// The issuer is registered for another cluster.
		"IAM takes it for another cluster": {&trustRun{iam: func(context.Context, string) (*iamv1.CheckClusterTokenTrustResponse, error) {
			return &iamv1.CheckClusterTokenTrustResponse{ClusterId: "w2", Subject: clusterTokenUser}, nil
		}}, "w2"},
		"IAM reads another subject": {&trustRun{iam: func(context.Context, string) (*iamv1.CheckClusterTokenTrustResponse, error) {
			return &iamv1.CheckClusterTokenTrustResponse{ClusterId: "w3", Subject: "system:anonymous"}, nil
		}}, "system:anonymous"},
		"the cluster issues no token": {&trustRun{iam: trusted, tokenErr: errors.New("serviceaccounts/token is forbidden")},
			"forbidden"},
		"the cluster is not the registered one": {&trustRun{iam: trusted, issuer: "https://another.example"},
			"composition.cluster"},
	} {
		t.Run(name, func(t *testing.T) {
			check := tc.run.run(quick)

			if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, tc.want) {
				t.Errorf("%s = %+v, want %q", trustCheck, check, tc.want)
			}
			if tc.run.issuer != "" && len(tc.run.sent) != 0 {
				t.Errorf("sent a token of a cluster that is not the registered one")
			}
		})
	}
}

// iam-admin reads the registry again only now and then, and fetches the keys
// through a network that may still be opening.
func TestTrust_IsTriedUntilTheDeadline(t *testing.T) {
	tries := 0
	r := &trustRun{iam: func(ctx context.Context, token string) (*iamv1.CheckClusterTokenTrustResponse, error) {
		if tries++; tries < 3 {
			return nil, errors.New("unknown issuer")
		}
		return trusted(ctx, token)
	}}

	check := r.run(verify.Options{Wait: 5 * time.Second, Interval: time.Millisecond})

	if check.Status != preflight.StatusPass || tries != 3 {
		t.Errorf("%s = %+v after %d tries", trustCheck, check, tries)
	}
}

// A pass that is recorded lets the cluster become ACTIVE, so every check of
// design 6.4 has to be there: one that is dropped must not go unnoticed.
func TestRun_RunsEveryCheck(t *testing.T) {
	result := newIdentity(t).run()

	var names []string
	for _, c := range result.Checks {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	want := append([]string{"registration", "platform.recognition", "identity.audience", "identity.trust",
		"isolation", "to-platform.system", "to-platform.tenant", "end-to-end",
		"storage-ingress.volume", "storage-ingress.entrance", "monitoring"}, compositionChecks...)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("checks = %v, want %v", names, want)
	}
}

// What is recorded is the connection as it was before the checks: a change
// during them must void the pass.
func TestRun_KeepsTheFingerprintReadBeforeTheChecks(t *testing.T) {
	registration := &projectv1.ClusterInfo{ClusterId: "w3", Arch: "amd64", OidcIssuer: w3Issuer, ConnectionFingerprint: "sha256:before"}

	result := verify.Run(context.Background(), w3, quick, deps(healthy(), registration))

	if result.Fingerprint != "sha256:before" {
		t.Errorf("fingerprint = %q", result.Fingerprint)
	}
}

func TestRecord(t *testing.T) {
	passed := preflight.Report{{Name: "registration", Status: preflight.StatusPass}}
	for name, tc := range map[string]struct {
		result   verify.Result
		err      error
		recorded bool
		want     string
	}{
		"every check passed": {verify.Result{Checks: passed, Fingerprint: "fp"}, nil, true, ""},
		"a check failed": {verify.Result{Fingerprint: "fp", Checks: append(preflight.Report{},
			preflight.Check{Name: "isolation", Status: preflight.StatusFail})}, nil, false, "isolation"},
		"a check was skipped": {verify.Result{Fingerprint: "fp", Checks: append(slices.Clone(passed),
			preflight.Check{Name: "isolation", Status: preflight.StatusSkip})}, nil, false, "nothing was recorded"},
		"no check ran":                    {verify.Result{Fingerprint: "fp"}, nil, false, "no check"},
		"the registry has no fingerprint": {verify.Result{Checks: passed}, nil, false, "fingerprint"},
		"the Platform refuses":            {verify.Result{Checks: passed, Fingerprint: "fp"}, errors.New("the connection changed"), true, "the connection changed"},
	} {
		t.Run(name, func(t *testing.T) {
			var recorded []string

			err := verify.Record(context.Background(), "w3", tc.result, func(_ context.Context, id, fingerprint string) error {
				recorded = append(recorded, id+" "+fingerprint)
				return tc.err
			})

			if (len(recorded) == 1) != tc.recorded || (tc.recorded && recorded[0] != "w3 fp") {
				t.Errorf("recorded = %v, want recorded = %t", recorded, tc.recorded)
			}
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
