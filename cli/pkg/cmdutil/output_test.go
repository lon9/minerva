package cmdutil_test

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

type widget struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func widgetColumns() []cmdutil.Column[widget] {
	return []cmdutil.Column[widget]{
		{Header: "NAME", Value: func(w widget) string { return w.Name }},
		{Header: "COUNT", Value: func(w widget) string { return strconv.Itoa(w.Count) }},
	}
}

func TestParseFormat_DefaultsToTableOnEmptyString(t *testing.T) {
	// Act
	got, err := cmdutil.ParseFormat("")

	// Assert
	if err != nil {
		t.Fatalf("ParseFormat: %v", err)
	}
	if got != cmdutil.FormatTable {
		t.Errorf("ParseFormat(\"\") = %q, want %q", got, cmdutil.FormatTable)
	}
}

func TestParseFormat_RejectsUnknownFormat(t *testing.T) {
	// Act
	_, err := cmdutil.ParseFormat("xml")

	// Assert
	if err == nil {
		t.Fatal("ParseFormat(\"xml\"): want error, got nil")
	}
}

func TestPrint_Table_RendersHeaderAndSelectedColumns(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}
	items := []widget{{Name: "a", Count: 1}, {Name: "b", Count: 2}}

	// Act
	err := cmdutil.Print(buf, cmdutil.FormatTable, items, widgetColumns())

	// Assert
	if err != nil {
		t.Fatalf("Print: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "NAME") || !strings.Contains(out, "COUNT") {
		t.Errorf("output = %q, want header row", out)
	}
	if !strings.Contains(out, "a") || !strings.Contains(out, "b") {
		t.Errorf("output = %q, want both rows", out)
	}
}

func TestPrint_JSON_MarshalsFullItemsRegardlessOfColumns(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}
	items := []widget{{Name: "a", Count: 1}}

	// Act
	err := cmdutil.Print(buf, cmdutil.FormatJSON, items, widgetColumns())

	// Assert
	if err != nil {
		t.Fatalf("Print: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `"name"`) || !strings.Contains(out, `"count"`) {
		t.Errorf("output = %q, want JSON with both fields", out)
	}
}

func TestPrint_YAML_MarshalsFullItems(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}
	items := []widget{{Name: "a", Count: 1}}

	// Act
	err := cmdutil.Print(buf, cmdutil.FormatYAML, items, widgetColumns())

	// Assert
	if err != nil {
		t.Fatalf("Print: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "name: a") {
		t.Errorf("output = %q, want YAML with name field", out)
	}
}

func TestPrint_EmptyItems_TableStillPrintsHeader(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}

	// Act
	err := cmdutil.Print(buf, cmdutil.FormatTable, []widget{}, widgetColumns())

	// Assert
	if err != nil {
		t.Fatalf("Print: %v", err)
	}
	if !strings.Contains(buf.String(), "NAME") {
		t.Errorf("output = %q, want header row even with no items", buf.String())
	}
}

func TestPrint_UnknownFormatReturnsError(t *testing.T) {
	// Arrange
	buf := &bytes.Buffer{}

	// Act
	err := cmdutil.Print(buf, cmdutil.Format("xml"), []widget{{Name: "a"}}, widgetColumns())

	// Assert
	if err == nil {
		t.Fatal("Print() with unknown format: want error, got nil")
	}
}

func TestPrintOutput_RendersInTheFormatFromTheOutputFlag(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Flags().Set(cmdutil.FlagOutput, "json"); err != nil {
		t.Fatalf("set --output: %v", err)
	}

	// Act
	err := cmdutil.PrintOutput(cmd, []widget{{Name: "a", Count: 1}}, widgetColumns())

	// Assert
	if err != nil {
		t.Fatalf("PrintOutput: %v", err)
	}
	if !strings.Contains(out.String(), `"name": "a"`) {
		t.Errorf("output = %q, want json containing name", out.String())
	}
}

func TestPrintOutput_RejectsUnknownFormatWithoutWriting(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Flags().Set(cmdutil.FlagOutput, "xml"); err != nil {
		t.Fatalf("set --output: %v", err)
	}

	// Act
	err := cmdutil.PrintOutput(cmd, []widget{{Name: "a"}}, widgetColumns())

	// Assert
	if err == nil {
		t.Fatal("PrintOutput: want error for unknown format")
	}
	if out.Len() != 0 {
		t.Errorf("wrote %q despite the error", out.String())
	}
}
