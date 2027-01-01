package join

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// IAM is what join asks IAM Admin, with the operator's credential. The Go
// SDK's platform admin client is one.
type IAM interface {
	WhoAmI(ctx context.Context) (*iamv1.WhoAmIResponse, error)
	CreateInternalServiceAccount(ctx context.Context, name string) (*iamv1.CreateInternalServiceAccountResponse, error)
	RotateServiceAccountSecret(ctx context.Context, serviceAccountID string) (*iamv1.RotateServiceAccountSecretResponse, error)
	RegisterTrustedSystemService(ctx context.Context, serviceAccountID, serviceName, operatorEndpoint, serviceGroup string) error
	JoinServiceGroup(ctx context.Context, serviceAccountID, service string) error
}

const (
	// clientSecretField is the key of a client's Secret that holds the secret.
	clientSecretField = "secret"
	// secretVersionAnnotation on a Pod template holds the resourceVersion of
	// the client's Secret, which the Pods read at their start only.
	secretVersionAnnotation = "minerva.io/client-secret-version"
)

// trustedAccount is a trusted system ServiceAccount of one workload cluster,
// with a Hydra client of its own so that the clusters can be told apart. It is
// deploy/dev/cluster/bootstrap.sh's bootstrap_workload_sa.
type trustedAccount struct {
	// prefix and the cluster's id name the account.
	prefix string
	// named registers the service name <serviceName>-<id>, if serviceName is
	// set: Application Service tells by it which cluster calls.
	serviceName, serviceGroup string
	namespace, secret         string
	deployment                string
	release                   string
	// clientID are where the release's values hold the client id.
	clientID [][]string
}

var trustedAccounts = []trustedAccount{
	{
		// No service name: the backup bucket is named after the group, so
		// every cluster writes the same one (ADR-0092 Decision 3).
		prefix: "database-backup-credentials", serviceGroup: "database",
		namespace: "database", secret: "database-admin-hydra-client",
		deployment: "database-backup-credentials", release: "database-backup-credentials",
		clientID: [][]string{{"hydra", "clientID"}},
	},
	{
		prefix: "build-controller", serviceName: "build", serviceGroup: "build",
		namespace: "build", secret: "build-hydra-client",
		deployment: "build-controller", release: "build-controller",
		// It presents the same client to the registry's token endpoint.
		clientID: [][]string{{"hydra", "clientID"}, {"config", "registryToken", "clientID"}},
	},
	{
		prefix: "orchestrator", serviceGroup: "orchestrator",
		namespace: "paas-system", secret: "orchestrator-notification-hydra-client",
		deployment: "orchestrator", release: "orchestrator",
		clientID: [][]string{{"notification", "hydraClientID"}},
	},
	{
		prefix: "function-trigger-dispatcher", serviceGroup: "function",
		namespace: "function", secret: "function-trigger-dispatcher-hydra-client",
		deployment: "function-trigger-dispatcher", release: "function",
		clientID: [][]string{{"dispatcher", "hydra", "clientID"}},
	},
}

func (a trustedAccount) name(clusterID string) string { return a.prefix + "-" + clusterID }

func (a trustedAccount) registeredName(clusterID string) string {
	if a.serviceName == "" {
		return ""
	}
	return a.serviceName + "-" + clusterID
}

// trustedServices gives the cluster's components their clients and registers
// them as trusted. Registering gives authority, so only a human Operator may
// (ADR-0147). Another caller passes only where one has done it before.
func (r *run) trustedServices(ctx context.Context) (string, error) {
	iam, closer, err := r.deps.IAM(ctx)
	if err != nil {
		return "", fmt.Errorf("connect to IAM Admin: %w", err)
	}
	defer r.close(closer)

	caller, err := iam.WhoAmI(ctx)
	switch {
	// IAM Admin refuses the question itself to a trusted system service.
	case status.Code(err) == codes.PermissionDenied || (err == nil && !caller.GetIsOperator()):
		return r.alreadyTrusted(ctx)
	case err != nil:
		return "", fmt.Errorf("ask IAM Admin who the caller is: %w", err)
	}
	for _, account := range trustedAccounts {
		if err := r.trustAccount(ctx, iam, account); err != nil {
			return "", fmt.Errorf("%s: %w", account.name(r.cfg.ID), err)
		}
	}
	return fmt.Sprintf("%d trusted ServiceAccounts are registered", len(trustedAccounts)), nil
}

func (r *run) close(closer io.Closer) {
	if err := closer.Close(); err != nil {
		r.logf("close the connection to IAM Admin: %v", err)
	}
}

// alreadyTrusted passes when every client is in place: join writes a client id
// to the values only after its account is registered. The registrations
// themselves cannot be read without a human Operator.
func (r *run) alreadyTrusted(ctx context.Context) (string, error) {
	var missing []string
	for _, account := range trustedAccounts {
		secret, err := r.clientSecret(ctx, account)
		if err != nil {
			return "", err
		}
		values, err := clustervalues.ReadBootstrapValues(r.cfg.ValuesDir, r.cfg.ID, account.release)
		if err != nil {
			return "", err
		}
		if secret == "" || clustervalues.StringValue(values, account.clientID[0]...) == "" {
			missing = append(missing, account.name(r.cfg.ID))
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("a human Operator must register %s: registering gives authority. Run join as one, "+
			"after which this caller can run it again", strings.Join(missing, ", "))
	}
	return "the clients are in place; the registrations were not re-checked, which needs a human Operator", nil
}

// trustAccount creates or finds one account, makes the cluster's Secret and
// values hold its client, and registers it. A secret is shown only once, so it
// is rotated only when the one in the cluster is not known to be this client's.
func (r *run) trustAccount(ctx context.Context, iam IAM, account trustedAccount) error {
	created, err := iam.CreateInternalServiceAccount(ctx, account.name(r.cfg.ID))
	if err != nil {
		return fmt.Errorf("create the ServiceAccount: %w", err)
	}
	id, clientID := created.GetServiceAccount().GetServiceAccountId(), created.GetHydraClientId()
	if id == "" || clientID == "" {
		return errors.New("IAM Admin returned no ServiceAccount id or Hydra client id")
	}
	inPlace, err := r.holdsClient(ctx, account, clientID)
	if err != nil {
		return err
	}
	if !inPlace {
		secret := created.GetClientSecret()
		if secret == "" {
			r.logf("%s: no secret of this client can be recovered; rotating it", account.name(r.cfg.ID))
			rotated, err := iam.RotateServiceAccountSecret(ctx, id)
			if err != nil {
				return fmt.Errorf("rotate the client secret: %w", err)
			}
			clientID, secret = rotated.GetHydraClientId(), rotated.GetClientSecret()
		}
		if clientID == "" || secret == "" {
			return errors.New("IAM Admin returned no client secret")
		}
		object := secretObject(account.namespace, account.secret, map[string]string{clientSecretField: secret})
		if err := apply(ctx, r.target, fieldManager, object); err != nil {
			return err
		}
	}
	// On every run: a run may have stopped between the Secret and this.
	if err := iam.RegisterTrustedSystemService(ctx, id, account.registeredName(r.cfg.ID), "", account.serviceGroup); err != nil {
		return fmt.Errorf("register it as a trusted system service: %w", err)
	}
	return clustervalues.SetBootstrapValue(r.cfg.ValuesDir, r.cfg.ID, account.release, clientID, account.clientID...)
}

// clientSecret is the secret in the cluster, "" while there is none yet.
func (r *run) clientSecret(ctx context.Context, account trustedAccount) (string, error) {
	return r.clientSecretValue(ctx, account.namespace, account.secret, clientSecretField)
}

// clientSecretValue is the value of key in a Secret of the cluster, "" while the
// Secret is missing or still holds the placeholder.
func (r *run) clientSecretValue(ctx context.Context, namespace, name, key string) (string, error) {
	live, err := r.target.Get(ctx, "v1", "Secret", namespace, name)
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
	}
	encoded, _, _ := unstructured.NestedString(live.Object, "data", key)
	value, err := base64.StdEncoding.DecodeString(encoded)
	// The error of a decode could quote the value.
	if err != nil {
		return "", fmt.Errorf("secret %s/%s cannot be read", namespace, name)
	}
	if string(value) == placeholder {
		return "", nil
	}
	return string(value), nil
}

// holdsClient says whether the cluster holds a secret, and the values
// directory or the installed release names it as clientID's. The release is
// what a cluster wired by hand has.
func (r *run) holdsClient(ctx context.Context, account trustedAccount, clientID string) (bool, error) {
	secret, err := r.clientSecret(ctx, account)
	if err != nil || secret == "" {
		return false, err
	}
	values, err := clustervalues.ReadBootstrapValues(r.cfg.ValuesDir, r.cfg.ID, account.release)
	if err != nil {
		return false, err
	}
	if clustervalues.StringValue(values, account.clientID[0]...) == clientID {
		return true, nil
	}
	installed, err := r.releaseValues(ctx, account.namespace, account.release)
	if err != nil {
		return false, err
	}
	return clustervalues.StringValue(installed, account.clientID[0]...) == clientID, nil
}

// releaseValues are the values an installed release was given, nil if it is
// not installed. Any other failure is one: reading it as "holds nothing" would
// rotate a secret that running Pods use.
func (r *run) releaseValues(ctx context.Context, namespace, release string) (map[string]any, error) {
	out, err := r.deps.Output(ctx, Command{
		Name: "helm", Args: []string{"get", "values", release, "-n", namespace, "-o", "json"},
		Env: map[string]string{"KUBECONFIG": r.cfg.KubeconfigFile},
	})
	if err != nil {
		if strings.Contains(err.Error(), "release: not found") {
			return nil, nil
		}
		return nil, fmt.Errorf("read the values of release %s in %s: %w", release, namespace, err)
	}
	var values map[string]any
	// The error of a parse could quote the values.
	if err := json.Unmarshal(out, &values); err != nil {
		return nil, fmt.Errorf("the values of release %s in %s are not a JSON object", release, namespace)
	}
	return values, nil
}

// componentsAgain applies the helmfile with the client ids, restarts the
// components whose client Secret changed, and waits for them: the helmfile
// does not wait for those that had no client before.
func (r *run) componentsAgain(ctx context.Context) (string, error) {
	if _, err := r.components(ctx); err != nil {
		return "", err
	}
	for _, account := range trustedAccounts {
		if err := r.restartForSecret(ctx, account); err != nil {
			return "", err
		}
	}
	for _, account := range trustedAccounts {
		if err := r.waitReady(ctx, r.target, "apps/v1", "Deployment", account.namespace, account.deployment, rolledOut); err != nil {
			return "", err
		}
	}
	return "the components run with their clients", nil
}

// restartForSecret rolls a Deployment if its client's Secret changed since it
// was last told, whichever run changed it.
func (r *run) restartForSecret(ctx context.Context, account trustedAccount) error {
	secret, err := r.target.Get(ctx, "v1", "Secret", account.namespace, account.secret)
	if err != nil {
		return fmt.Errorf("read Secret %s/%s: %w", account.namespace, account.secret, err)
	}
	// A patch of a missing Deployment would try to create one.
	if _, err := r.target.Get(ctx, "apps/v1", "Deployment", account.namespace, account.deployment); err != nil {
		return fmt.Errorf("read Deployment %s/%s: %w", account.namespace, account.deployment, err)
	}
	patch := object("apps/v1", "Deployment", account.namespace, account.deployment)
	patch.Object["spec"] = map[string]any{"template": map[string]any{"metadata": map[string]any{
		"annotations": map[string]any{secretVersionAnnotation: secret.GetResourceVersion()},
	}}}
	return apply(ctx, r.target, fieldManager, patch)
}
