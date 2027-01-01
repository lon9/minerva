package main

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"testing"
)

func args(extra ...string) []string {
	return append([]string{"-name", "n1", "-api-host", "api-platform.example.com", "-ip", "10.0.0.1",
		"-servers", "10.0.0.1,10.0.0.2,10.0.0.3"}, extra...)
}

func TestTheArchiveHasTheFilesAndTheInstallScriptWithTheirModes(t *testing.T) {
	// Arrange
	var out bytes.Buffer

	// Act
	if err := run(args(), strings.NewReader("token\n"), &out); err != nil {
		t.Fatal(err)
	}

	// Assert
	modes := map[string]int64{}
	r := tar.NewReader(&out)
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(h.Name, "/") {
			t.Errorf("%s is absolute", h.Name)
		}
		modes["/"+h.Name] = h.Mode
	}
	for path, want := range map[string]int64{installPath: 0o700, "/etc/rancher/k3s/config.yaml": 0o600, "/etc/rancher/k3s/cluster-token": 0o600} {
		if modes[path] != want {
			t.Errorf("%s has mode %o, want %o", path, modes[path], want)
		}
	}
}

func TestNothingIsWrittenWhenAParameterIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		token string
	}{
		"no token":        {args(), ""},
		"unknown to join": {args("-join", "10.0.0.9"), "token"},
		"unknown flag":    {args("-nope"), "token"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(tc.args, strings.NewReader(tc.token), &out); err == nil || out.Len() != 0 {
				t.Errorf("err = %v, %d bytes written", err, out.Len())
			}
		})
	}
}
