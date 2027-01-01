package join

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
)

const (
	// clientSecretPrefix names a workload cluster's client certificate and its
	// Secret in the Platform's cert-manager Namespace.
	clientSecretPrefix = "workload-client-"
	// serverSecret is the certificate of the Platform's workload entry point,
	// whose ca.crt is the server CA.
	serverSecret = "minerva-workload-mtls"
)

// clientCertificateTargets are the Secrets of a workload cluster that hold its
// client certificate.
var clientCertificateTargets = []struct{ namespace, name string }{
	{"iam", "iam-nodeagent-backend-tls"},
	{"traefik", "otlp-client-tls"},
}

// platformCertificates renders the mTLS objects of the Platform's cluster, split
// into the client certificate of this cluster and what every cluster shares.
func (r *run) platformCertificates() (own *unstructured.Unstructured, shared []*unstructured.Unstructured, err error) {
	objects, err := r.template(mtlsManifest, "minerva.example", r.cfg.Platform.Domain, "__CLUSTER_ID__", r.cfg.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, o := range objects {
		if o.GetKind() == "Certificate" && o.GetName() == clientSecretPrefix+r.cfg.ID {
			own = o
			continue
		}
		shared = append(shared, o)
	}
	if own == nil {
		return nil, nil, fmt.Errorf("%s has no certificate %s%s", mtlsManifest, clientSecretPrefix, r.cfg.ID)
	}
	return own, shared, nil
}

// guardPlatformCertificates checks what join would find in the Platform's
// cluster: that creating the shared certificates overwrites nothing, and that a
// server certificate it already has, which join leaves as it is, covers every
// name this cluster would connect to.
func (r *run) guardPlatformCertificates(ctx context.Context) (string, error) {
	if r.platform == nil {
		return "", errors.New("not checked: the Platform's cluster could not be reached")
	}
	_, shared, err := r.platformCertificates()
	if err != nil {
		return "", err
	}
	var problems []error
	server := false
	for _, wanted := range shared {
		if wanted.GetKind() != "Certificate" {
			continue
		}
		server = server || wanted.GetName() == serverSecret
		live, err := r.platform.Get(ctx, wanted.GetAPIVersion(), "Certificate", wanted.GetNamespace(), wanted.GetName())
		switch {
		case apierrors.IsNotFound(err):
			problems = append(problems, r.unclaimedSecret(ctx, wanted))
		case err != nil:
			return "", fmt.Errorf("read the Platform's certificates (the Platform needs cert-manager): %w", err)
		case wanted.GetName() == serverSecret:
			problems = append(problems, coversNames(wanted, live))
		}
	}
	if !server {
		return "", fmt.Errorf("%s has no certificate %s", mtlsManifest, serverSecret)
	}
	return "nothing of the Platform's would be overwritten", errors.Join(problems...)
}

// unclaimedSecret refuses to create a certificate whose Secret is already
// there: cert-manager would write a new certificate over it, for a CA with a
// new key.
func (r *run) unclaimedSecret(ctx context.Context, certificate *unstructured.Unstructured) error {
	name, _, _ := unstructured.NestedString(certificate.Object, "spec", "secretName")
	_, err := r.platform.Get(ctx, "v1", "Secret", certificate.GetNamespace(), name)
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("read the Platform's Secret %s/%s: %w", certificate.GetNamespace(), name, err)
	}
	return fmt.Errorf("the Platform has the Secret %s/%s but no Certificate %s: join would overwrite it, and clusters "+
		"that trust it would be cut off", certificate.GetNamespace(), name, certificate.GetName())
}

func coversNames(wanted, live *unstructured.Unstructured) error {
	names, _, _ := unstructured.NestedStringSlice(wanted.Object, "spec", "dnsNames")
	have, _, _ := unstructured.NestedStringSlice(live.Object, "spec", "dnsNames")
	missing := slices.DeleteFunc(names, func(name string) bool { return slices.Contains(have, name) })
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("the Platform's certificate %s/%s lacks the names %s; join does not change a certificate "+
		"that other clusters use, so add them there first", live.GetNamespace(), serverSecret, strings.Join(missing, ", "))
}

// certificateSecret is the Secret cert-manager keeps a certificate in.
func certificateSecret(certificate *unstructured.Unstructured) (string, error) {
	name, _, _ := unstructured.NestedString(certificate.Object, "spec", "secretName")
	if name == "" {
		return "", fmt.Errorf("the certificate %s/%s names no Secret", certificate.GetNamespace(), certificate.GetName())
	}
	return name, nil
}

// mtls issues the cluster's client certificate in the Platform's cluster and
// delivers it, with the Platform's server CA, to the cluster. The CA keys
// never leave the Platform. The copy does not renew itself: running join again
// delivers the current one.
//
// What the clusters share is only created where it is missing, never applied
// over: cert-manager issues a changed certificate again with a new key
// (rotationPolicy defaults to Always), and a new CA key would cut off every
// cluster already joined.
func (r *run) mtls(ctx context.Context) (string, error) {
	own, shared, err := r.platformCertificates()
	if err != nil {
		return "", err
	}
	for _, o := range append([]*unstructured.Unstructured{namespaceObject("traefik")}, shared...) {
		created, err := r.platform.Create(ctx, o)
		if err != nil {
			return "", fmt.Errorf("create %s %s/%s (the Platform needs cert-manager): %w", o.GetKind(), o.GetNamespace(), o.GetName(), err)
		}
		if created {
			r.logf("created %s %s/%s on the Platform", o.GetKind(), o.GetNamespace(), o.GetName())
		}
	}
	if err := apply(ctx, r.platform, fieldManager, own); err != nil {
		return "", fmt.Errorf("the Platform needs cert-manager: %w", err)
	}
	client := clientSecretPrefix + r.cfg.ID
	if err := r.waitCertificate(ctx, r.platform, "cert-manager", client); err != nil {
		return "", err
	}
	if err := r.waitCertificate(ctx, r.platform, "traefik", serverSecret); err != nil {
		return "", err
	}
	certificate, err := secretData(ctx, r.platform, "cert-manager", client, "tls.crt", "tls.key")
	if err != nil {
		return "", err
	}
	server, err := secretData(ctx, r.platform, "traefik", serverSecret, "ca.crt")
	if err != nil {
		return "", err
	}
	data := map[string]string{"tls.crt": certificate["tls.crt"], "tls.key": certificate["tls.key"], "ca.crt": server["ca.crt"]}
	for _, target := range clientCertificateTargets {
		if err := apply(ctx, r.target, fieldManager, secretObject(target.namespace, target.name, data)); err != nil {
			return "", err
		}
	}
	for _, namespace := range clustervalues.PlatformCANamespaces() {
		ca := configMapObject(namespace, clustervalues.PlatformCAConfigMap,
			map[string]string{clustervalues.PlatformCAKey: server["ca.crt"]})
		if err := apply(ctx, r.target, fieldManager, ca); err != nil {
			return "", err
		}
	}
	return "the client certificate and the server CA are delivered", nil
}
