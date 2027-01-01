package auditlog

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func decodeMetadata(t *testing.T, metadata string) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(metadata), &got); err != nil {
		t.Fatalf("metadata %q is not a JSON object: %v", metadata, err)
	}
	return got
}

// paddedMetadata is valid metadata of exactly total bytes.
func paddedMetadata(total int) string {
	return `{"pad":"` + strings.Repeat("x", total-len(`{"pad":""}`)) + `"}`
}

func TestMetadataWithClientID_addsTheClientIDToTheEventsOwnMetadata(t *testing.T) {
	tests := []struct {
		name     string
		metadata string
		want     map[string]any
	}{
		{"no metadata", "", map[string]any{"client_id": "cli"}},
		{"an empty object", "{}", map[string]any{"client_id": "cli"}},
		{"an object with fields", `{"name":"web","keys":["a","b"]}`, map[string]any{
			"name": "web", "keys": []any{"a", "b"}, "client_id": "cli",
		}},
		{"a client_id the sender wrote is replaced by the token's", `{"client_id":"forged","name":"web"}`, map[string]any{
			"name": "web", "client_id": "cli",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got := decodeMetadata(t, MetadataWithClientID(tt.metadata, "cli"))

			// Assert
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(tt.want)
			if string(gotJSON) != string(wantJSON) {
				t.Errorf("metadata = %s, want %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestMetadataWithClientID_leavesMetadataAloneWhenThereIsNothingToAdd(t *testing.T) {
	tests := []struct {
		name     string
		metadata string
		clientID string
	}{
		{"an empty client ID", `{"name":"web"}`, ""},
		{"an empty client ID and no metadata", "", ""},
		{"metadata that is a JSON array", `[1,2]`, "cli"},
		{"metadata that is not JSON", `not json`, "cli"},
		{"metadata that is JSON null", `null`, "cli"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got := MetadataWithClientID(tt.metadata, tt.clientID)

			// Assert
			if got != tt.metadata {
				t.Errorf("metadata = %q, want it unchanged (%q)", got, tt.metadata)
			}
		})
	}
}

func TestMetadataWithClientID_boundsTheClientIDWithoutSplittingARune(t *testing.T) {
	// Arrange: 3-byte runes, so the byte limit falls inside one
	clientID := strings.Repeat("あ", 200)

	// Act
	got := decodeMetadata(t, MetadataWithClientID("", clientID))["client_id"].(string)

	// Assert
	if len(got) > maxClientIDBytes {
		t.Errorf("client_id is %d bytes, want at most %d", len(got), maxClientIDBytes)
	}
	if !utf8.ValidString(got) || !strings.HasPrefix(clientID, got) || got == "" {
		t.Errorf("client_id = %q, want a valid, non-empty prefix of the original", got)
	}
}

func TestMetadataWithClientID_dropsTheClientIDRatherThanPushTheEventOverTheWritersLimit(t *testing.T) {
	// Arrange: metadata that is valid on its own but leaves no room
	metadata := paddedMetadata(MaxMetadataBytes)

	// Act
	got := MetadataWithClientID(metadata, "cli")

	// Assert: the writer refuses an oversize event and never resends it, so the
	// event is kept and the client ID given up
	if got != metadata {
		t.Errorf("metadata changed (%d bytes), want it unchanged: losing the client ID beats losing the event", len(got))
	}
}
