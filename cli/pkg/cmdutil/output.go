// Package cmdutil holds the shared CLI plumbing every service command
// package builds on (docs/design/cli-sdk-design.md 6.3 章, 7 章): profile
// resolution -> SDK Client construction (Factory, factory.go), the
// table/json/yaml output formatter (this file), the destructive-operation
// confirmation prompt (confirm.go), and gRPC status -> human error message
// mapping (error.go).
//
// It lives under cli/pkg (not cli/internal) solely so cli-operator, a
// separate command tree in this same Go module, can import it
// (docs/design/operator-cli-sdk-design.md 3 章). That is not a commitment to
// external/cross-module compatibility - this package is still considered
// private to this module's own CLIs, just not to Go's "internal" visibility
// rule specifically.
package cmdutil

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"
)

// Format is the --output/-o value (design doc 7 章).
type Format string

const (
	FormatTable Format = "table"
	FormatJSON  Format = "json"
	FormatYAML  Format = "yaml"
)

// ParseFormat validates a --output/-o flag value, defaulting an empty string
// to FormatTable (design doc 7 章: "table(既定)").
func ParseFormat(s string) (Format, error) {
	switch Format(s) {
	case "", FormatTable:
		return FormatTable, nil
	case FormatJSON:
		return FormatJSON, nil
	case FormatYAML:
		return FormatYAML, nil
	default:
		return "", fmt.Errorf("cmdutil: unknown --output %q (want table, json, or yaml)", s)
	}
}

// Column describes one table column a command opts into displaying for a
// resource of type T (design doc 7 章: "人間向けのカラム選定のみ各コマンドが指定する").
type Column[T any] struct {
	Header string
	Value  func(T) string
}

// Print renders items in format to out. table renders only the caller-chosen
// columns; json/yaml marshal each item's full structure so
// --output=json|yaml consumers see every field regardless of what table
// chooses to show (design doc 9 章's forward-compatibility note).
func Print[T any](out io.Writer, format Format, items []T, columns []Column[T]) error {
	switch format {
	case "", FormatTable:
		return printTable(out, items, columns)
	case FormatJSON:
		doc, err := structuredItems(items)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(doc)
	case FormatYAML:
		// YAML is converted from the same JSON document so both formats
		// share one set of keys and value forms.
		doc, err := structuredItems(items)
		if err != nil {
			return err
		}
		var generic any
		if err := json.Unmarshal(doc, &generic); err != nil {
			return err
		}
		enc := yaml.NewEncoder(out)
		if err := enc.Encode(generic); err != nil {
			return err
		}
		return enc.Close()
	default:
		return fmt.Errorf("cmdutil: unknown output format %q (want table, json, or yaml)", format)
	}
}

func printTable[T any](out io.Writer, items []T, columns []Column[T]) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	headers := make([]string, len(columns))
	for i, c := range columns {
		headers[i] = c.Header
	}
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, item := range items {
		row := make([]string, len(columns))
		for i, c := range columns {
			row[i] = c.Value(item)
		}
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	return tw.Flush()
}

// protoJSON renders proto messages in the canonical proto3 JSON form
// (enum names, RFC 3339 timestamps, lowerCamelCase keys), the same form the
// MCP server returns. Unpopulated fields are kept so consumers see every
// field.
var protoJSON = protojson.MarshalOptions{EmitUnpopulated: true}

// structuredItems encodes items as one JSON array. Proto messages use
// protojson; any other item falls back to encoding/json.
func structuredItems[T any](items []T) (json.RawMessage, error) {
	encoded := make([]json.RawMessage, len(items))
	for i, item := range items {
		var (
			b   []byte
			err error
		)
		if msg, ok := any(item).(proto.Message); ok {
			b, err = protoJSON.Marshal(msg)
		} else {
			b, err = json.Marshal(item)
		}
		if err != nil {
			return nil, fmt.Errorf("cmdutil: encode item %d: %w", i, err)
		}
		encoded[i] = b
	}
	return json.Marshal(encoded)
}

// PrintOne renders a single resource. table shows one row; json/yaml emit a
// single object rather than a one-element array, so scripts read `.field`
// instead of `.[0].field`. List commands keep using Print.
func PrintOne[T any](out io.Writer, format Format, item T, columns []Column[T]) error {
	if format != FormatJSON && format != FormatYAML {
		return Print(out, format, []T{item}, columns)
	}
	doc, err := structuredItems([]T{item})
	if err != nil {
		return err
	}
	var one []json.RawMessage
	if err := json.Unmarshal(doc, &one); err != nil {
		return err
	}
	if format == FormatJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(one[0])
	}
	var generic any
	if err := json.Unmarshal(one[0], &generic); err != nil {
		return err
	}
	enc := yaml.NewEncoder(out)
	if err := enc.Encode(generic); err != nil {
		return err
	}
	return enc.Close()
}
