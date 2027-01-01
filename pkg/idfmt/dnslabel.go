package idfmt

import "regexp"

// MaxEnvironmentIDLength keeps "env-<environment_id>" within a Kubernetes
// Namespace name's 63 characters.
const MaxEnvironmentIDLength = 59

// DNS1123Label matches a Namespace-name-safe token: lowercase alphanumerics
// and '-', starting and ending with an alphanumeric.
var DNS1123Label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// IsEnvironmentID reports whether s can be an environment id: a DNS-1123
// label short enough to be embedded in a Namespace name.
func IsEnvironmentID(s string) bool {
	return len(s) <= MaxEnvironmentIDLength && DNS1123Label.MatchString(s)
}
