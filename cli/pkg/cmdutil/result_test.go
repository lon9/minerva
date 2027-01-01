package cmdutil_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// runWith runs a command whose body is run, under the real global flags.
func runWith(run func(*cobra.Command) error, args ...string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(&cobra.Command{Use: "do", RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd) }})
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(append([]string{"do"}, args...))
	err = root.Execute()
	return out.String(), errOut.String(), err
}

// projectID reads stdout as exactly one JSON object.
func projectID(t *testing.T, stdout string) string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var doc struct{ ProjectID string }
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, stdout)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one document:\n%s", stdout)
	}
	return doc.ProjectID
}

func TestAddGlobalFlags_RefusesAnUnknownFormatBeforeTheCommandRuns(t *testing.T) {
	ran := false
	_, _, err := runWith(func(*cobra.Command) error { ran = true; return nil }, "-o", "jsno")
	if err == nil || ran {
		t.Errorf("err = %v, ran = %v; want a refusal before the command runs", err, ran)
	}
}

func TestPrintResult_IsASentenceOrTheDocument(t *testing.T) {
	run := func(cmd *cobra.Command) error {
		if err := cmdutil.PrintResult(cmd, &projectv1.Project{ProjectId: "p1"}, "Created project %s.\n", "p1"); err != nil {
			return err
		}
		_, err := io.WriteString(cmdutil.Notes(cmd), "a hint\n")
		return err
	}

	text, textErr, err := runWith(run)
	if err != nil || text != "Created project p1.\na hint\n" || textErr != "" {
		t.Errorf("table: stdout = %q, stderr = %q, err = %v", text, textErr, err)
	}
	doc, docErr, err := runWith(run, "-o", "json")
	if err != nil || projectID(t, doc) != "p1" || docErr != "a hint\n" {
		t.Errorf("json: stdout = %q, stderr = %q, err = %v", doc, docErr, err)
	}
}

func TestAwaitResult_WritesOneDocument(t *testing.T) {
	for _, tt := range []struct {
		name    string
		waitErr error
		want    string
	}{
		{"the final state when the wait ends well", nil, "final"},
		{"what was started when it does not", errors.New("timed out"), "started"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, err := runWith(func(cmd *cobra.Command) error {
				_, err := cmdutil.AwaitResult(cmd, &projectv1.Project{ProjectId: "started"}, func() (*projectv1.Project, error) {
					return &projectv1.Project{ProjectId: "final"}, tt.waitErr
				})
				return err
			}, "-o", "json")
			if !errors.Is(err, tt.waitErr) {
				t.Errorf("err = %v, want %v", err, tt.waitErr)
			}
			if got := projectID(t, stdout); got != tt.want {
				t.Errorf("document = %q, want %q", got, tt.want)
			}
		})
	}
}
