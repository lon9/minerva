package cmdutil_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
)

func sampleRelease() *releasev1.Release {
	return &releasev1.Release{
		ReleaseId:  "r-1",
		Status:     &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"},
		CreateTime: timestamppb.New(time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC)),
	}
}

func releaseColumnsForTest() []cmdutil.Column[*releasev1.Release] {
	return []cmdutil.Column[*releasev1.Release]{{Header: "ID", Value: func(r *releasev1.Release) string { return r.GetReleaseId() }}}
}

func TestPrint_JSON_ProtoMessagesUseProtojsonForm(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}

	// Act
	err := cmdutil.Print(buf, cmdutil.FormatJSON, []*releasev1.Release{sampleRelease()}, releaseColumnsForTest())

	// Assert
	if err != nil {
		t.Fatalf("Print: %v", err)
	}
	var got []map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not a JSON array: %v\n%s", err, buf.String())
	}
	if phaseOf(got[0]) != "RESOURCE_PHASE_AVAILABLE" {
		t.Errorf("status.phase = %v, want enum name", got[0]["status"])
	}
	if got[0]["createTime"] != "2026-11-18T01:02:03Z" {
		t.Errorf("createTime = %v, want RFC 3339", got[0]["createTime"])
	}
}

func TestPrint_YAML_ProtoMessagesUseSameKeysAsJSON(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}

	// Act
	err := cmdutil.Print(buf, cmdutil.FormatYAML, []*releasev1.Release{sampleRelease()}, releaseColumnsForTest())

	// Assert
	if err != nil {
		t.Fatalf("Print: %v", err)
	}
	var got []map[string]any
	if err := yaml.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	if got[0]["releaseId"] != "r-1" || phaseOf(got[0]) != "RESOURCE_PHASE_AVAILABLE" {
		t.Errorf("yaml = %v, want protojson keys and enum name", got[0])
	}
	if strings.Contains(buf.String(), "releaseid") {
		t.Errorf("yaml keys are lower-cased Go field names: %s", buf.String())
	}
}

func TestPrintOne_JSON_EmitsASingleObject(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}

	// Act
	err := cmdutil.PrintOne(buf, cmdutil.FormatJSON, sampleRelease(), releaseColumnsForTest())

	// Assert
	if err != nil {
		t.Fatalf("PrintOne: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not a JSON object: %v\n%s", err, buf.String())
	}
	if got["releaseId"] != "r-1" {
		t.Errorf("releaseId = %v", got["releaseId"])
	}
}

func TestPrintOne_YAML_EmitsASingleMapping(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}

	// Act
	err := cmdutil.PrintOne(buf, cmdutil.FormatYAML, sampleRelease(), releaseColumnsForTest())

	// Assert
	if err != nil {
		t.Fatalf("PrintOne: %v", err)
	}
	var got map[string]any
	if err := yaml.Unmarshal(buf.Bytes(), &got); err != nil || phaseOf(got) != "RESOURCE_PHASE_AVAILABLE" {
		t.Errorf("yaml = %v, err = %v", got, err)
	}
}

// phaseOf reads status.phase from a decoded protojson object.
func phaseOf(m map[string]any) any {
	status, _ := m["status"].(map[string]any)
	return status["phase"]
}
