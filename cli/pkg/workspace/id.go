package workspace

import "strings"

const (
	workspaceIDPrefix = "ws-"
	workspaceIDSuffix = 10
	idAlphabet        = "abcdefghijklmnopqrstuvwxyz0123456789"
)

// isWorkspaceID reports whether ref has the shape of a Workspace id ("ws-" and ten characters of
// [a-z0-9]). It mirrors pkg/workloadid.Valid, which this Apache-2.0 package cannot import
// (scripts/check-license-boundary.sh).
func isWorkspaceID(ref string) bool {
	suffix, ok := strings.CutPrefix(ref, workspaceIDPrefix)
	if !ok || len(suffix) != workspaceIDSuffix {
		return false
	}
	return strings.Trim(suffix, idAlphabet) == ""
}
