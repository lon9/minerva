package platform

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"
	"time"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

func volumes(err error, names ...string) iter.Seq2[*applicationv1.Volume, error] {
	return func(yield func(*applicationv1.Volume, error) bool) {
		for _, n := range names {
			if !yield(&applicationv1.Volume{Name: n, VolumeId: "vol-" + n}, nil) {
				return
			}
		}
		if err != nil {
			yield(nil, err)
		}
	}
}

func TestVolumeIDByName(t *testing.T) {
	id, err := volumeID(volumes(nil, "other", "repo"), "repo")
	if err != nil || id != "vol-repo" {
		t.Errorf("id, err = %q, %v", id, err)
	}
	if _, err := volumeID(volumes(nil, "other"), "repo"); err == nil {
		t.Error("want error for a missing Volume")
	}
	boom := errors.New("boom")
	if _, err := volumeID(volumes(boom), "repo"); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func workspace(phase commonv1.ResourcePhase, reason string) *workspacev1.Workspace {
	return &workspacev1.Workspace{Status: &commonv1.ResourceStatus{Phase: phase, Reason: reason}}
}

func TestWaitAvailable(t *testing.T) {
	progress := commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
	cases := map[string]struct {
		states []*workspacev1.Workspace
		want   string // "" means success
	}{
		"becomes available": {states: []*workspacev1.Workspace{workspace(progress, "Provisioning"), workspace(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Ready")}},
		"failed":            {states: []*workspacev1.Workspace{workspace(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "ToolMissing")}, want: "ToolMissing"},
		"blocked":           {states: []*workspacev1.Workspace{workspace(progress, "ImagePullFailed")}, want: "ImagePullFailed"},
		"never starts":      {states: []*workspacev1.Workspace{workspace(progress, "Unschedulable")}, want: "Unschedulable"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			next := 0
			get := func(context.Context) (*workspacev1.Workspace, error) {
				w := c.states[min(next, len(c.states)-1)]
				next++
				return w, nil
			}

			err := waitAvailable(context.Background(), get, time.Millisecond, 50*time.Millisecond)

			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestFileContentReadsTextAndBinary(t *testing.T) {
	text := &workspacev1.ReadFileResponse{Content: &workspacev1.ReadFileResponse_Text{Text: "hi"}}
	data := &workspacev1.ReadFileResponse{Content: &workspacev1.ReadFileResponse_Data{Data: []byte{0xff}}}
	if got := fileContent(text); string(got) != "hi" {
		t.Errorf("text = %q", got)
	}
	if got := fileContent(data); len(got) != 1 || got[0] != 0xff {
		t.Errorf("data = %v", got)
	}
}

// What a failed command printed is shown and logged, and the workspace chose it.
func TestCommandErrorKeepsOnlyTheEndOfStderr(t *testing.T) {
	code := int32(1)
	err := commandError(&workspacev1.ExecCommandResponse{
		ExitCode: &code, Stderr: strings.Repeat("x", 100_000) + "fatal: the reason",
	})

	if err == nil || !strings.HasSuffix(err.Error(), "fatal: the reason") || len(err.Error()) > 1024 {
		t.Errorf("err of %d bytes", len(fmt.Sprint(err)))
	}
}
