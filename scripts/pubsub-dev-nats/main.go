// Command pubsub-dev-nats prepares the local Tenant NATS (docker-compose.yml's
// "pubsub" profile) for pubsub-admin: it keeps the NATS operator key in the
// dev cluster's Kubernetes Secret store (the same place pubsub-admin reads it
// from, PUBSUB_ADMIN_OPERATOR_KEY_REF in PUBSUB_ADMIN_KEY_NAMESPACE) and writes
// the operator-mode server conf, operator JWT and system .creds into a
// directory the compose service mounts. Run by scripts/dev-up.sh --pubsub.
//
// With -production it instead creates the Kubernetes Secrets the
// deploy/helm/nats-tenant and deploy/helm/pubsub-admin charts consume
// (see docs/guides/RUNBOOK.md, "PubSub Service (operations)").
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/lon9/minerva/pkg/natsaccount"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "pubsub-dev-nats:", err)
		os.Exit(1)
	}
}

func run() error {
	outDir := flag.String("out", "tmp/nats-tenant", "directory the generated files are written to")
	namespace := flag.String("namespace", "pubsub", "namespace of the Secrets holding the NATS keys (PUBSUB_ADMIN_KEY_NAMESPACE)")
	operatorRef := flag.String("operator-key-ref", "operator", "Secret name of the operator signing key seed (PUBSUB_ADMIN_OPERATOR_KEY_REF)")
	identityRef := flag.String("identity-key-ref", "operator-identity", "Secret name of the operator identity (trust root) seed; pubsub-admin never reads it")
	identityNamespace := flag.String("identity-namespace", "", "namespace of the identity key Secret (default: -namespace; in production use one pubsub-admin's Role cannot read)")
	rotateTo := flag.String("rotate-signing-key", "", "-production: create this signing key Secret and add it to the operator JWT (ADR-0107 step 1)")
	retire := flag.String("retire-signing-key", "", "-production: public key of a signing key to remove from the operator JWT (ADR-0107 step 3)")
	production := flag.Bool("production", false, "create the Secrets the Helm charts mount instead of writing files to -out")
	tenantNamespace := flag.String("tenant-namespace", "nats-tenant", "-production: namespace of the nats-tenant release")
	authSecret := flag.String("auth-secret", "nats-tenant-auth", "-production: Secret for nats-tenant's authSecretName (auth.conf, operator.jwt)")
	credsSecret := flag.String("creds-secret", "nats-system-creds", "-production: Secret in -namespace for pubsub-admin's config.systemCredsSecretRef (key sys.creds)")
	kubeContext := flag.String("kube-context", "", "kube context of the Platform cluster (keys, system creds); default: the current context")
	tenantKubeContext := flag.String("tenant-kube-context", "", "-production: kube context of the dedicated NATS cluster. Unset: nats-tenant runs in the Platform cluster")
	flag.Parse()

	ctx := context.Background()
	clientset, err := clientsetForContext(*kubeContext)
	if err != nil {
		return err
	}
	if *tenantKubeContext != "" && !*production {
		return fmt.Errorf("-tenant-kube-context needs -production")
	}
	tenantClientset := clientset
	if *tenantKubeContext != "" {
		if tenantClientset, err = clientsetForContext(*tenantKubeContext); err != nil {
			return err
		}
	}
	idNS := *identityNamespace
	if idNS == "" {
		idNS = *namespace
	}
	keys := operatorKeys{
		identity:    natsaccount.NewSecretKeyStore(clientset.CoreV1().Secrets(idNS)),
		identityRef: *identityRef,
		signing:     natsaccount.NewSecretKeyStore(clientset.CoreV1().Secrets(*namespace)),
		signingRef:  *operatorRef,
	}
	if (*rotateTo != "" || *retire != "") && !*production {
		return fmt.Errorf("-rotate-signing-key and -retire-signing-key need -production")
	}
	if *production {
		// Namespaces belong to the deployment tooling here; only the Secrets
		// are written.
		target := secretTarget{
			tenantSecrets: tenantClientset.CoreV1().Secrets(*tenantNamespace),
			adminSecrets:  clientset.CoreV1().Secrets(*namespace),
			authName:      *authSecret,
			credsName:     *credsSecret,
			separate:      *tenantKubeContext != "",
		}
		switch {
		case *rotateTo != "":
			pub, err := rotateSigningKey(ctx, keys, *rotateTo, target)
			if err != nil {
				return err
			}
			fmt.Printf("signing key %s (Secret %s/%s) added to the operator JWT; restart nats-tenant, then point pubsub-admin's PUBSUB_ADMIN_OPERATOR_KEY_REF at %s\n", pub, *namespace, *rotateTo, *rotateTo)
			return nil
		case *retire != "":
			if err := retireSigningKey(ctx, keys, *retire, target); err != nil {
				return err
			}
			fmt.Printf("signing key %s removed from the operator JWT; restart nats-tenant, then delete its Secret\n", *retire)
			return nil
		}
		created, err := bootstrapSecrets(ctx, keys, target)
		if err != nil {
			return err
		}
		if created {
			fmt.Printf("wrote Secret %s/%s and %s/%s\n", *tenantNamespace, *authSecret, *namespace, *credsSecret)
		} else {
			fmt.Printf("Secret %s/%s already exists; left as is (delete it and the nats-tenant PVCs to start over)\n", *tenantNamespace, *authSecret)
		}
		return nil
	}

	_, err = clientset.CoreV1().Namespaces().Create(ctx,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: *namespace}}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create namespace %q: %w", *namespace, err)
	}

	created, err := generate(ctx, keys, *outDir)
	if err != nil {
		return err
	}
	if created {
		fmt.Printf("wrote Tenant NATS operator-mode files to %s\n", *outDir)
	} else {
		fmt.Printf("%s already holds a complete setup; left as is (delete it, the nats-tenant volume and Secret %q to start over)\n", *outDir, *operatorRef)
	}
	return nil
}

// clientsetForContext builds a client for the named kube context, or for the
// default one (KUBECONFIG's current context) when name is empty.
func clientsetForContext(name string) (*kubernetes.Clientset, error) {
	restCfg, err := ctrlconfig.GetConfigWithContext(name)
	if err != nil {
		return nil, fmt.Errorf("load kubernetes config for context %q (set KUBECONFIG, see `make dev-cluster-up`): %w", name, err)
	}
	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("build kubernetes client for context %q: %w", name, err)
	}
	return clientset, nil
}
