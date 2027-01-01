package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func run(t *testing.T, in string) (map[string]any, error) {
	t.Helper()
	var out bytes.Buffer
	err := serve(strings.NewReader(in), &out)
	if err != nil {
		return nil, err
	}
	var got map[string]any
	if jerr := json.Unmarshal(out.Bytes(), &got); jerr != nil {
		t.Fatalf("output is not JSON: %v: %q", jerr, out.String())
	}
	return got, nil
}

func TestServeReturnsPodTokenAsProjectAgentCredentials(t *testing.T) {
	// Arrange
	in := `{"apiVersion":"credentialprovider.kubelet.k8s.io/v1","kind":"CredentialProviderRequest",
		"image":"registry.minerva.example/proj/app:v1","serviceAccountToken":"pod.jwt.token"}`

	// Act
	got, err := run(t, in)

	// Assert
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	if got["apiVersion"] != "credentialprovider.kubelet.k8s.io/v1" || got["kind"] != "CredentialProviderResponse" {
		t.Fatalf("wrong envelope: %v", got)
	}
	if got["cacheKeyType"] != "Registry" {
		t.Fatalf("cacheKeyType = %v, want Registry", got["cacheKeyType"])
	}
	auth := got["auth"].(map[string]any)
	cred := auth["registry.minerva.example"].(map[string]any)
	if cred["username"] != "project-agent-token" || cred["password"] != "pod.jwt.token" {
		t.Fatalf("credential = %v", cred)
	}
}

func TestServeKeysAuthByRegistryHostIncludingPort(t *testing.T) {
	got, err := run(t, `{"image":"minerva-dev-control-plane:30500/p/app@sha256:abc","serviceAccountToken":"t"}`)
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	if _, ok := got["auth"].(map[string]any)["minerva-dev-control-plane:30500"]; !ok {
		t.Fatalf("auth keys = %v", got["auth"])
	}
}

func TestServeFailsWhenKubeletSentNoToken(t *testing.T) {
	_, err := run(t, `{"image":"registry.minerva.example/p/app:v1"}`)
	if err == nil {
		t.Fatal("want error when serviceAccountToken is missing (kubelet < 1.34 or tokenAttributes unset)")
	}
}

func TestServeFailsOnImageWithoutRegistryHost(t *testing.T) {
	_, err := run(t, `{"image":"ubuntu:22.04","serviceAccountToken":"t"}`)
	if err == nil {
		t.Fatal("want error: an image with no registry host is not ours")
	}
}

func TestServeFailsOnMalformedInput(t *testing.T) {
	if _, err := run(t, `not json`); err == nil {
		t.Fatal("want error on malformed request")
	}
}

func TestServeDoesNotEchoTheTokenInErrors(t *testing.T) {
	_, err := run(t, `{"image":"ubuntu","serviceAccountToken":"secret.jwt"}`)
	if err == nil || strings.Contains(err.Error(), "secret.jwt") {
		t.Fatalf("error must exist and not leak the token: %v", err)
	}
}
