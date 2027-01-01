package cmdutil

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

// FormatTime renders a proto Timestamp field for table output (design doc 7
// 章's per-command column selection), returning an empty string for an unset
// field instead of the zero-time epoch.
func FormatTime(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().Format(time.RFC3339)
}
