package join_test

import (
	"context"
	"fmt"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// fakeIAM keeps ServiceAccounts and trusted registrations. A secret is issued
// at the creation and at each rotation, as IAM Admin does.
type fakeIAM struct {
	world *world
	// whoAmIErr and notOperator are who the caller is.
	whoAmIErr   error
	notOperator bool
	accounts    map[string]int // by name: the number of secrets issued
	registered  map[string]string
	rotations   []string
	registerErr error
	// registerRefused is the one account registerErr is for; "" is every one.
	registerRefused string
	// groupMembers are the accounts of each service group, by service.
	groupMembers map[string][]string
	joinErr      error
}

func newFakeIAM(w *world) *fakeIAM {
	return &fakeIAM{world: w, accounts: map[string]int{}, registered: map[string]string{}, groupMembers: map[string][]string{}}
}

// asAutomation answers as IAM Admin answers cluster-automation.
func (i *fakeIAM) asAutomation() {
	i.whoAmIErr = status.Error(codes.PermissionDenied, "only an Operator may call this")
}

func (i *fakeIAM) WhoAmI(context.Context) (*iamv1.WhoAmIResponse, error) {
	if i.whoAmIErr != nil {
		return nil, i.whoAmIErr
	}
	return &iamv1.WhoAmIResponse{UserId: "user-1", IsOperator: !i.notOperator}, nil
}

func clientID(name string) string { return "client-" + name }

func (i *fakeIAM) secret(name string) string {
	return fmt.Sprintf("s3cr3t-%s-%d", name, i.accounts[name])
}

func (i *fakeIAM) CreateInternalServiceAccount(_ context.Context, name string) (*iamv1.CreateInternalServiceAccountResponse, error) {
	_, existed := i.accounts[name]
	response := &iamv1.CreateInternalServiceAccountResponse{
		ServiceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa-" + name, Name: name},
		HydraClientId:  clientID(name), AlreadyExisted: existed,
	}
	if !existed {
		i.world.record("iam create %s", name)
		i.accounts[name] = 1
		response.ClientSecret = i.secret(name)
	}
	return response, nil
}

func (i *fakeIAM) RotateServiceAccountSecret(_ context.Context, id string) (*iamv1.RotateServiceAccountSecretResponse, error) {
	name := id[len("sa-"):]
	i.world.record("iam rotate %s", name)
	i.rotations = append(i.rotations, name)
	i.accounts[name]++
	return &iamv1.RotateServiceAccountSecretResponse{HydraClientId: clientID(name), ClientSecret: i.secret(name)}, nil
}

func (i *fakeIAM) RegisterTrustedSystemService(_ context.Context, id, serviceName, operatorEndpoint, group string) error {
	if i.registerErr != nil && (i.registerRefused == "" || id == "sa-"+i.registerRefused) {
		return i.registerErr
	}
	i.world.record("iam register %s", id)
	i.registered[id] = serviceName + "|" + operatorEndpoint + "|" + group
	return nil
}

func (i *fakeIAM) JoinServiceGroup(_ context.Context, id, service string) error {
	if i.joinErr != nil {
		return i.joinErr
	}
	i.world.record("iam join %s %s", service, id)
	if !slices.Contains(i.groupMembers[service], id) {
		i.groupMembers[service] = append(i.groupMembers[service], id)
	}
	return nil
}

func (i *fakeIAM) changed() []string {
	return slices.DeleteFunc(slices.Clone(i.world.changes), func(c string) bool { return len(c) < 4 || c[:4] != "iam " })
}

// workloadDeployments are the Deployments join restarts for their clients.
var workloadDeployments = []platformDeployment{
	{"paas-system", "orchestrator", "orchestrator"},
	{"build", "build-controller", "build-controller"},
	{"database", "database-backup-credentials", "database-backup-credentials"},
	{"function", "function-trigger-dispatcher", "function-trigger-dispatcher"},
}

// installWorkload is what the workload helmfile leaves behind: the
// Deployments, with the annotations an upgrade keeps.
func (f *fixture) installWorkload() {
	for _, s := range workloadDeployments {
		k := key("Deployment", s.namespace, s.name)
		if _, ok := f.target.objects[k]; !ok {
			f.target.objects[k] = deployment(s)
		}
	}
}

func restartAnnotation(f *fixture, s platformDeployment) string {
	o, ok := f.target.objects[key("Deployment", s.namespace, s.name)]
	if !ok {
		return ""
	}
	value, _, _ := unstructured.NestedString(o.Object, "spec", "template", "metadata", "annotations", "minerva.io/client-secret-version")
	return value
}
