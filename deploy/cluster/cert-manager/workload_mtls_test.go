package certmanager

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

type mtlsObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		SecretName  string   `yaml:"secretName"`
		IsCA        bool     `yaml:"isCA"`
		CommonName  string   `yaml:"commonName"`
		DNSNames    []string `yaml:"dnsNames"`
		Usages      []string `yaml:"usages"`
		Duration    string   `yaml:"duration"`
		RenewBefore string   `yaml:"renewBefore"`
		IssuerRef   struct {
			Name string `yaml:"name"`
			Kind string `yaml:"kind"`
		} `yaml:"issuerRef"`
		PrivateKey struct {
			Algorithm      string `yaml:"algorithm"`
			RotationPolicy string `yaml:"rotationPolicy"`
		} `yaml:"privateKey"`
		CA *struct {
			SecretName string `yaml:"secretName"`
		} `yaml:"ca"`
	} `yaml:"spec"`
}

func loadWorkloadMTLS(t *testing.T) map[string]mtlsObject {
	t.Helper()
	raw, err := os.ReadFile("workload-mtls.yaml")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]mtlsObject{}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var o mtlsObject
		if err := dec.Decode(&o); err != nil {
			break
		}
		if o.Kind == "" {
			continue
		}
		out[o.Kind+"/"+o.Metadata.Name] = o
	}
	return out
}

func mustGet(t *testing.T, objs map[string]mtlsObject, key string) mtlsObject {
	t.Helper()
	o, ok := objs[key]
	if !ok {
		t.Fatalf("%s not defined in workload-mtls.yaml (have %d objects)", key, len(objs))
	}
	return o
}

// Two independent CAs, so a client certificate can never pass as a server certificate (the same
// split deploy/dev/cluster/workload-mtls.sh makes).
func TestWorkloadMTLS_ServerAndClientCAsAreSeparate(t *testing.T) {
	objs := loadWorkloadMTLS(t)
	serverCA := mustGet(t, objs, "ClusterIssuer/workload-server-ca")
	clientCA := mustGet(t, objs, "ClusterIssuer/workload-client-ca")
	if serverCA.Spec.CA == nil || clientCA.Spec.CA == nil || serverCA.Spec.CA.SecretName == clientCA.Spec.CA.SecretName {
		t.Fatalf("server and client CA issuers must sign with different Secrets: %+v / %+v", serverCA.Spec.CA, clientCA.Spec.CA)
	}
	for _, n := range []string{"workload-server-ca", "workload-client-ca"} {
		c := mustGet(t, objs, "Certificate/"+n)
		if !c.Spec.IsCA {
			t.Errorf("%s must be a CA certificate", n)
		}
		if c.Metadata.Namespace != "cert-manager" {
			t.Errorf("%s namespace = %q, want cert-manager (ClusterIssuer secrets are read from there)", n, c.Metadata.Namespace)
		}
	}
}

// The server certificate is what Traefik's workload entryPoint presents; it must cover every
// public name on that entryPoint and land in the Secret the chart mounts.
func TestWorkloadMTLS_ServerCertificateCoversEveryWorkloadHost(t *testing.T) {
	c := mustGet(t, loadWorkloadMTLS(t), "Certificate/minerva-workload-mtls")
	if c.Metadata.Namespace != "traefik" || c.Spec.SecretName != "minerva-workload-mtls" {
		t.Errorf("target = %s/%s, want traefik/minerva-workload-mtls", c.Metadata.Namespace, c.Spec.SecretName)
	}
	for _, h := range []string{"workload", "hydra", "s3", "iam-authz", "otlp"} {
		if !slices.Contains(c.Spec.DNSNames, h+".minerva.example") {
			t.Errorf("dnsNames %v lack %s.minerva.example", c.Spec.DNSNames, h)
		}
	}
	if c.Spec.IssuerRef.Name != "workload-server-ca" || c.Spec.IssuerRef.Kind != "ClusterIssuer" {
		t.Errorf("issuerRef = %+v, want ClusterIssuer workload-server-ca", c.Spec.IssuerRef)
	}
	if !slices.Contains(c.Spec.Usages, "server auth") || slices.Contains(c.Spec.Usages, "client auth") {
		t.Errorf("usages = %v, want server auth only", c.Spec.Usages)
	}
	if c.Spec.PrivateKey.RotationPolicy != "Always" || c.Spec.RenewBefore == "" {
		t.Errorf("the server key must rotate on renewal and renewBefore must be set: %+v", c.Spec)
	}
}

// Traefik trusts the client CA's public certificate only. cert-manager exposes a CA certificate
// as ca.crt of whatever it issues, so an issued leaf is the way to publish it without the CA key.
func TestWorkloadMTLS_ClientCAIsPublishedWithoutItsKey(t *testing.T) {
	c := mustGet(t, loadWorkloadMTLS(t), "Certificate/minerva-workload-client-ca")
	if c.Metadata.Namespace != "traefik" || c.Spec.SecretName != "minerva-workload-client-ca" {
		t.Errorf("target = %s/%s, want traefik/minerva-workload-client-ca", c.Metadata.Namespace, c.Spec.SecretName)
	}
	if c.Spec.IssuerRef.Name != "workload-client-ca" {
		t.Errorf("issuerRef = %+v, want workload-client-ca", c.Spec.IssuerRef)
	}
	if c.Spec.IsCA {
		t.Error("the publishing leaf must not itself be a CA")
	}
}

// One client certificate per workload cluster, for iam-nodeagent and the OTLP exporter.
func TestWorkloadMTLS_ClientCertificateTemplateIsClientAuthOnly(t *testing.T) {
	c := mustGet(t, loadWorkloadMTLS(t), "Certificate/workload-client-__CLUSTER_ID__")
	if c.Spec.IssuerRef.Name != "workload-client-ca" {
		t.Errorf("issuerRef = %+v, want workload-client-ca", c.Spec.IssuerRef)
	}
	if !slices.Contains(c.Spec.Usages, "client auth") || slices.Contains(c.Spec.Usages, "server auth") {
		t.Errorf("usages = %v, want client auth only", c.Spec.Usages)
	}
	if c.Spec.CommonName != "iam-nodeagent-__CLUSTER_ID__" {
		t.Errorf("commonName = %q, want iam-nodeagent-__CLUSTER_ID__ (the dev script's naming)", c.Spec.CommonName)
	}
}
