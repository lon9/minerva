// Package certmanager holds the cert-manager manifests for the tenant
// wildcard certificate (ADR-0080) and the tests that pin how it is wired to
// Traefik's default TLSStore.
package certmanager

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type certificate struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		SecretName string   `yaml:"secretName"`
		DNSNames   []string `yaml:"dnsNames"`
		IssuerRef  struct {
			Name string `yaml:"name"`
			Kind string `yaml:"kind"`
		} `yaml:"issuerRef"`
	} `yaml:"spec"`
}

func TestAppsWildcardCertificate_IsIssuedIntoTheTLSStoreSecret(t *testing.T) {
	data, err := os.ReadFile("apps-wildcard-certificate.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var c certificate
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c.Kind != "Certificate" {
		t.Fatalf("kind = %q, want Certificate", c.Kind)
	}
	// Traefik's default TLSStore lives in the traefik namespace and reads
	// this Secret (deploy/dev/traefik/apps/tlsstore.yaml).
	if c.Metadata.Namespace != "traefik" || c.Spec.SecretName != "apps-wildcard-tls" {
		t.Errorf("target = %s/%s, want traefik/apps-wildcard-tls", c.Metadata.Namespace, c.Spec.SecretName)
	}
	if len(c.Spec.DNSNames) != 1 || c.Spec.DNSNames[0] != "*.__APPS_DOMAIN__" {
		t.Errorf("dnsNames = %v, want exactly [*.__APPS_DOMAIN__] (one wildcard, no per-app certs)", c.Spec.DNSNames)
	}
	if c.Spec.IssuerRef.Name == "" || c.Spec.IssuerRef.Kind != "ClusterIssuer" {
		t.Errorf("issuerRef = %+v, want a named ClusterIssuer", c.Spec.IssuerRef)
	}
}

func TestAppsWildcardIssuer_UsesDNS01Only(t *testing.T) {
	data, err := os.ReadFile("apps-clusterissuer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	// A wildcard can only be issued via DNS-01; credentials stay with the
	// infra owner (a pre-created Secret), never in this repo.
	if !strings.Contains(s, "dns01:") || strings.Contains(s, "http01:") {
		t.Error("issuer must use dns01 solvers only")
	}
	if !strings.Contains(s, "__ACME_EMAIL__") || !strings.Contains(s, "__DNS01_SOLVER__") {
		t.Error("issuer must leave the ACME email and DNS provider solver as placeholders for infra")
	}
}
