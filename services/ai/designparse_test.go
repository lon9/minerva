package ai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const parseMeta = `{"summary":"A bucket.","design_notes":["n"],"unsupported":["GPU"],"assumptions":["private"]}`

func TestParseDesign(t *testing.T) {
	tests := []struct {
		name         string
		text         string
		wantOK       bool
		wantManifest string
		wantSummary  string
	}{
		{
			name:         "reads the metadata object and the yaml block",
			text:         parseMeta + "\n```yaml\nkind: Bucket\nmetadata:\n  name: assets\n```",
			wantOK:       true,
			wantManifest: "kind: Bucket\nmetadata:\n  name: assets",
			wantSummary:  "A bucket.",
		},
		{
			name:         "tolerates prose and a json fence around the metadata",
			text:         "Here is the design.\n```json\n" + parseMeta + "\n```\n```yml\nkind: Bucket\n```\nDone.",
			wantOK:       true,
			wantManifest: "kind: Bucket",
			wantSummary:  "A bucket.",
		},
		{
			name:         "keeps the manifest when the metadata is not valid json",
			text:         `{"summary": "oops", "unsupported": [}` + "\n```yaml\nkind: Bucket\n```",
			wantOK:       true,
			wantManifest: "kind: Bucket",
		},
		{
			name:         "a manifest with backslash-m text no longer depends on json escaping",
			text:         parseMeta + "\n```yaml\nkind: Config\\metadata:\n  name: x\n```",
			wantOK:       true,
			wantManifest: "kind: Config\\metadata:\n  name: x",
			wantSummary:  "A bucket.",
		},
		{
			name:        "no yaml block means no manifest",
			text:        parseMeta,
			wantOK:      false,
			wantSummary: parseMeta,
		},
		{
			name:        "an empty yaml block means no manifest",
			text:        parseMeta + "\n```yaml\n\n```",
			wantOK:      false,
			wantSummary: parseMeta + "\n```yaml\n\n```",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseDesign(tt.text)

			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.wantManifest, got.ManifestYAML)
			require.Equal(t, tt.wantSummary, got.Summary)
		})
	}
}

func TestParseDesign_ReadsEveryMetadataField(t *testing.T) {
	got, ok := parseDesign(parseMeta + "\n```yaml\nkind: Bucket\n```")

	require.True(t, ok)
	require.Equal(t, []string{"n"}, got.DesignNotes)
	require.Equal(t, []string{"GPU"}, got.Unsupported)
	require.Equal(t, []string{"private"}, got.Assumptions)
}
