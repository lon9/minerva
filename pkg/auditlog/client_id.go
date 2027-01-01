package auditlog

import (
	"encoding/json"

	"github.com/lon9/minerva/pkg/idfmt"
)

const (
	// MaxMetadataBytes is the longest metadata the writer accepts. It refuses a
	// longer one and the client never resends it, so a sender that adds to an
	// event's metadata must stay under it (TestMaxMetadataBytesIsTheWritersLimit
	// pins this to the writer).
	MaxMetadataBytes = 16 * 1024

	// maxClientIDBytes bounds the client ID copied into metadata. Hydra
	// generates client IDs, so real ones are far shorter; the bound keeps a
	// token from an unusual client from costing an event its metadata budget.
	maxClientIDBytes = 256
)

// MetadataWithClientID returns metadata with the OAuth2 client the caller's
// token was issued to recorded under "client_id" (audit-log-design.md 7章:
// telling an MCP-driven change from a CLI or Console one after the fact).
//
// The client ID comes from the verified token, so it replaces a "client_id" the
// sender wrote itself. The rest of the metadata is kept as it was. Recording the
// client ID is best effort and never costs the event anything:
//
//   - an empty clientID leaves metadata unchanged;
//   - metadata that is not a JSON object is returned unchanged, not replaced;
//   - if adding the client ID would push the metadata over MaxMetadataBytes, it
//     is dropped, since an oversize event is refused and never resent.
func MetadataWithClientID(metadata, clientID string) string {
	if clientID == "" {
		return metadata
	}
	fields := map[string]json.RawMessage{}
	if metadata != "" {
		// "null" decodes without error into a nil map; that is not an object.
		if err := json.Unmarshal([]byte(metadata), &fields); err != nil || fields == nil {
			return metadata
		}
	}
	id, err := json.Marshal(truncateUTF8(clientID, maxClientIDBytes))
	if err != nil {
		return metadata
	}
	fields["client_id"] = id
	merged, err := json.Marshal(fields)
	if err != nil || len(merged) > MaxMetadataBytes {
		return metadata
	}
	return string(merged)
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}

// MetadataJSON renders key/value pairs as a JSON object for an Event's
// Metadata, dropping empty values and truncating each value to maxValue bytes
// without splitting a rune. A trailing key without a value is ignored.
func MetadataJSON(maxValue int, pairs ...string) string {
	fields := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fields[pairs[i]] = truncateUTF8(pairs[i+1], maxValue)
		}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return string(b)
}
