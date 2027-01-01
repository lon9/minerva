package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/caller"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

// secretAccessTimeout bounds one read, so an unresponsive gateway cannot hold the create.
const secretAccessTimeout = 10 * time.Second

// SecretAccessor reads one secret version as the principal authorization names. Errors are
// Connect errors carrying the Secret Service's code.
type SecretAccessor interface {
	AccessSecretVersion(ctx context.Context, authorization, projectID, name string, version int32) ([]byte, error)
}

// PlatformSecretAccessor reads through Secret Service's internal SecretPlatformService
// (ADR-0156): the call is made as config-admin and names the end user by their own token.
// The permission check, the audit record and the rate limit are all the user's, and the
// value reaches only config-admin, so an MCP client can reference a Secret it cannot read.
type PlatformSecretAccessor struct {
	client secretv1.SecretPlatformServiceClient
}

var _ SecretAccessor = (*PlatformSecretAccessor)(nil)

// NewPlatformSecretAccessor builds an accessor over client, which must authenticate as
// config-admin's trusted ServiceAccount.
func NewPlatformSecretAccessor(client secretv1.SecretPlatformServiceClient) *PlatformSecretAccessor {
	return &PlatformSecretAccessor{client: client}
}

// AccessSecretVersion reads the value of one version.
func (a *PlatformSecretAccessor) AccessSecretVersion(ctx context.Context, authorization, projectID, name string, version int32) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, secretAccessTimeout)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, strings.ToLower(caller.SubjectAuthorizationHeader), authorization)
	resp, err := a.client.AccessSecretVersionOnBehalf(ctx, &secretv1.AccessSecretVersionOnBehalfRequest{ProjectId: projectID, SecretName: name, Version: version})
	if err != nil {
		st := status.Convert(err)
		return nil, connect.NewError(connect.Code(st.Code()), st.Message())
	}
	return resp.GetData(), nil
}

// resolveSecretRefs reads every referenced version, each once, and returns the environment
// variables they become.
func (s *Service) resolveSecretRefs(ctx context.Context, in CreateInput) (map[string]string, error) {
	if len(in.SecretRefs) == 0 {
		return nil, nil
	}
	if s.accessor == nil {
		return nil, fmt.Errorf("%w: it is not configured", ErrSecretServiceUnavailable)
	}
	if in.Authorization == "" {
		return nil, fmt.Errorf("%w: the request carries no Authorization header to forward", ErrSecretUnauthenticated)
	}
	type version struct {
		secret string
		number int32
	}
	read := make(map[version]string, len(in.SecretRefs))
	values := make(map[string]string, len(in.SecretRefs))
	total := 0
	for k, v := range in.Data {
		total += len(k) + len(v)
	}
	for _, ref := range in.SecretRefs {
		key := version{secret: ref.Secret, number: ref.Version}
		value, ok := read[key]
		if !ok {
			data, err := s.accessor.AccessSecretVersion(ctx, in.Authorization, in.ProjectID, ref.Secret, ref.Version)
			if err != nil {
				return nil, secretRefError(ref, err)
			}
			// An environment variable is a C string, and a K8s Secret's stringData is JSON.
			if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
				return nil, invalidArgument("secret_refs %q: the value must be UTF-8 text without NUL bytes to be an environment variable", ref.Name)
			}
			value = string(data)
			read[key] = value
		}
		// Checked as it grows: one value may be copied under many names.
		if total += len(ref.Name) + len(value); total > maxTotalBytes {
			return nil, invalidArgument("keys and values, secrets included, must total at most %d bytes", maxTotalBytes)
		}
		values[ref.Name] = value
	}
	return values, nil
}

// secretRefError translates the Secret Service's answer without repeating its text.
func secretRefError(ref paasv1beta1.SecretRef, err error) error {
	var target error
	switch connect.CodeOf(err) {
	case connect.CodeNotFound, connect.CodeInvalidArgument:
		return invalidArgument("secret_refs %q: secret %q version %d does not exist", ref.Name, ref.Secret, ref.Version)
	case connect.CodePermissionDenied:
		target = ErrSecretAccessDenied
	case connect.CodeUnauthenticated:
		target = ErrSecretUnauthenticated
	case connect.CodeFailedPrecondition:
		target = ErrSecretVersionUnavailable
	case connect.CodeResourceExhausted:
		target = ErrSecretRateLimited
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeUnimplemented:
		// Unimplemented is what a gateway with no route to SecretService looks like.
		target = ErrSecretServiceUnavailable
	default:
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return fmt.Errorf("config: read secret %s version %d: %w", ref.Secret, ref.Version, err)
	}
	return fmt.Errorf("%w: secret_refs %q (secret %q version %d)", target, ref.Name, ref.Secret, ref.Version)
}

func sortedSecretRefs(refs []paasv1beta1.SecretRef) []paasv1beta1.SecretRef {
	if len(refs) == 0 {
		return nil
	}
	out := slices.Clone(refs)
	slices.SortFunc(out, func(a, b paasv1beta1.SecretRef) int { return strings.Compare(a.Name, b.Name) })
	return out
}
