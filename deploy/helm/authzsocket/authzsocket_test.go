// Package authzsocket guards the client side of the iam-nodeagent socket: a
// chart that mounts the socket directory but does not join the socket's group
// can never connect (the file is 0660, group-owned by socketGID), and pkg/authz
// silently falls back to the direct IAM Authz call.
package authzsocket

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var defaultSocketGID = regexp.MustCompile(`(?m)^socketGID:\s*(\d+)`)

func nodeAgentSocketGID(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../iam-nodeagent/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := defaultSocketGID.FindSubmatch(b)
	if m == nil {
		t.Fatal("iam-nodeagent/values.yaml has no socketGID")
	}
	return string(m[1])
}

func TestClientChartsJoinTheNodeAgentSocketGroup(t *testing.T) {
	// Arrange
	gid := nodeAgentSocketGID(t)
	templates, err := filepath.Glob("../*/templates/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	clientValues := regexp.MustCompile(`(?m)^authz:\n(?:[ ]+.*\n|\n)*?[ ]+socketGID:\s*` + gid + `\b`)
	checked := 0

	for _, tpl := range templates {
		chart := strings.Split(filepath.ToSlash(tpl), "/")[1]
		if chart == "iam-nodeagent" {
			continue
		}
		body, err := os.ReadFile(tpl)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "authz-socket-dir") {
			continue
		}
		checked++

		// Act
		joins := strings.Contains(string(body), "supplementalGroups: [{{ .Values.authz.socketGID }}]")
		values, err := os.ReadFile(filepath.Join("..", chart, "values.yaml"))
		if err != nil {
			t.Fatal(err)
		}

		// Assert
		if !joins {
			t.Errorf("%s mounts the socket directory but does not add authz.socketGID to supplementalGroups", tpl)
		}
		if !clientValues.Match(values) {
			t.Errorf("%s/values.yaml has no authz.socketGID defaulting to %s", chart, gid)
		}
	}
	if checked == 0 {
		t.Fatal("found no client chart; the glob is wrong")
	}
}
