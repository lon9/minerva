package storage

import (
	"regexp"

	"github.com/lon9/minerva/pkg/idfmt"
)

// systemBucketPrefix is reserved for internal system buckets (ADR-0092).
// Tenant buckets are always "bkt-<uid>" (physicalName), so the two never
// collide.
const systemBucketPrefix = "sys-"

// maxSystemBucketNameLength is the S3 bucket name limit.
const maxSystemBucketNameLength = 63

// systemBucketPattern is exactly what SystemBucketName produces: the prefix, a
// DNS-1123 service name, a hyphen and a hyphen-free purpose. Anything else
// (wildcards, paths, other names) is refused so a bucket name can never widen
// a session policy's resource ARNs.
var systemBucketPattern = regexp.MustCompile(`^sys-[a-z0-9]([-a-z0-9]*[a-z0-9])?-[a-z0-9]+$`)

// purposePattern forbids hyphens: the last hyphen of a system bucket name is
// then always the service/purpose separator, so two different (service,
// purpose) pairs can never map to the same bucket ("build"+"logs-x" would
// otherwise collide with "build-logs"+"x").
var purposePattern = regexp.MustCompile(`^[a-z0-9]+$`)

// SystemBucketName derives the physical bucket name of a system bucket from
// the caller's verified service name and its purpose. The service name must
// come from the authenticated Caller, never from a request field: it is what
// confines a service to its own buckets.
func SystemBucketName(serviceName, purpose string) (string, error) {
	if !idfmt.DNS1123Label.MatchString(serviceName) {
		return "", invalidArgument("service name is malformed")
	}
	if !purposePattern.MatchString(purpose) {
		return "", invalidArgument("purpose must be lower-case letters and digits only")
	}
	name := systemBucketPrefix + serviceName + "-" + purpose
	if len(name) > maxSystemBucketNameLength {
		return "", invalidArgument("system bucket name must be at most %d characters", maxSystemBucketNameLength)
	}
	return name, nil
}

// isSystemBucketName reports whether name is a well-formed system bucket name.
func isSystemBucketName(name string) bool {
	return len(name) <= maxSystemBucketNameLength && systemBucketPattern.MatchString(name)
}
