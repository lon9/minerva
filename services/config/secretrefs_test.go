package config_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/services/config"
)

const (
	testAuthorization = "Bearer caller-token"
	secretSentinel    = "s3nt1nel-value"
)

// fakeSecretAccessor stands in for SecretService. values and errs are keyed by "name/version".
type fakeSecretAccessor struct {
	values map[string]string
	errs   map[string]error
	calls  []string
	tokens []string
}

func (f *fakeSecretAccessor) AccessSecretVersion(_ context.Context, authorization, projectID, name string, version int32) ([]byte, error) {
	key := fmt.Sprintf("%s/%d", name, version)
	f.calls = append(f.calls, projectID+"/"+key)
	f.tokens = append(f.tokens, authorization)
	if err := f.errs[key]; err != nil {
		return nil, err
	}
	v, ok := f.values[key]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, "no such secret version")
	}
	return []byte(v), nil
}

func secretRef(env, secret string, version int32) paasv1beta1.SecretRef {
	return paasv1beta1.SecretRef{Name: env, Secret: secret, Version: version}
}

func secretRefInput(refs ...paasv1beta1.SecretRef) config.CreateInput {
	in := createInput("app")
	in.Data = nil
	in.SecretRefs, in.Authorization = refs, testAuthorization
	return in
}

func createWithAccessor(t *testing.T, accessor config.SecretAccessor, in config.CreateInput) (*paasv1beta1.ConfigRevision, *fakeSecretStore, error) {
	t.Helper()
	store := newSecretStore()
	c := newClient(t, readyEnvironment(testProject), existingDatabase(testDatabaseID), existingKVStore(testKVID))
	svc := config.NewService(c, fakeDirectory{}, store, config.WithSecretAccessor(accessor))
	rev, err := svc.CreateConfigRevision(context.Background(), in)
	if err != nil {
		var list paasv1beta1.ConfigRevisionList
		require.NoError(t, c.List(context.Background(), &list))
		require.Empty(t, list.Items, "a failed create must leave no ConfigRevision")
	}
	return rev, store, err
}

func TestCreateConfigRevision_RefusesSecretRefsTheCallerMayNotRead(t *testing.T) {
	// Arrange
	accessor := &fakeSecretAccessor{errs: map[string]error{
		"api-key/1": connect.NewError(connect.CodePermissionDenied, "permission denied"),
	}}

	// Act
	_, store, err := createWithAccessor(t, accessor, secretRefInput(secretRef("API_KEY", "api-key", 1)))

	// Assert
	require.ErrorIs(t, err, config.ErrSecretAccessDenied)
	require.Empty(t, store.secrets)
}

func TestCreateConfigRevision_OneUnresolvableSecretRefWritesNothing(t *testing.T) {
	cases := map[connect.Code]error{
		connect.CodeNotFound:           config.ErrInvalidArgument,
		connect.CodeInvalidArgument:    config.ErrInvalidArgument,
		connect.CodeFailedPrecondition: config.ErrSecretVersionUnavailable,
		connect.CodeResourceExhausted:  config.ErrSecretRateLimited,
		connect.CodeUnauthenticated:    config.ErrSecretUnauthenticated,
		connect.CodeUnavailable:        config.ErrSecretServiceUnavailable,
		// A gateway with no route to SecretService answers 404, which Connect reports as this.
		connect.CodeUnimplemented:    config.ErrSecretServiceUnavailable,
		connect.CodeDeadlineExceeded: config.ErrSecretServiceUnavailable,
	}
	for code, want := range cases {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange
			accessor := &fakeSecretAccessor{
				values: map[string]string{"ok/1": secretSentinel},
				errs:   map[string]error{"broken/2": connect.NewError(code, "upstream")},
			}

			// Act
			_, store, err := createWithAccessor(t, accessor, secretRefInput(secretRef("A", "ok", 1), secretRef("B", "broken", 2)))

			// Assert
			require.ErrorIs(t, err, want)
			require.NotContains(t, err.Error(), secretSentinel)
			require.Empty(t, store.secrets)
		})
	}
}

func TestCreateConfigRevision_ResolvesSecretRefsWithTheCallersTokenIntoTheSecret(t *testing.T) {
	// Arrange
	accessor := &fakeSecretAccessor{values: map[string]string{"api-key/3": secretSentinel}}
	in := secretRefInput(secretRef("Z_KEY", "api-key", 3), secretRef("A_KEY", "api-key", 3))

	// Act
	rev, store, err := createWithAccessor(t, accessor, in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{testProject + "/api-key/3"}, accessor.calls, "one read per secret version")
	require.Equal(t, []string{testAuthorization}, accessor.tokens)
	require.Equal(t, []paasv1beta1.SecretRef{in.SecretRefs[1], in.SecretRefs[0]}, rev.Spec.SecretRefs)
	require.Equal(t, "cfg-app-1", rev.Spec.SecretName)
	require.Equal(t, map[string]string{"A_KEY": secretSentinel, "Z_KEY": secretSentinel},
		store.secrets[config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}])
}

func TestCreateConfigRevision_RejectsInvalidSecretRefsWithoutReadingAnything(t *testing.T) {
	many := make([]paasv1beta1.SecretRef, 51)
	for i := range many {
		many[i] = secretRef(fmt.Sprintf("K%d", i), "api-key", 1)
	}
	one := func(r paasv1beta1.SecretRef) func(*config.CreateInput) {
		return func(in *config.CreateInput) { in.SecretRefs = []paasv1beta1.SecretRef{r} }
	}
	cases := map[string]func(*config.CreateInput){
		"no version":             one(secretRef("A", "api-key", 0)),
		"negative version":       one(secretRef("A", "api-key", -1)),
		"no secret":              one(secretRef("A", "", 1)),
		"bad variable name":      one(secretRef("1-bad", "api-key", 1)),
		"reserved variable name": one(secretRef("MINERVA_X", "api-key", 1)),
		"duplicate name": func(in *config.CreateInput) {
			in.SecretRefs = []paasv1beta1.SecretRef{secretRef("A", "api-key", 1), secretRef("A", "other", 1)}
		},
		"name also in data": func(in *config.CreateInput) {
			in.Data = map[string]string{"A": "x"}
			in.SecretRefs = []paasv1beta1.SecretRef{secretRef("A", "api-key", 1)}
		},
		"name also in database_refs": func(in *config.CreateInput) {
			in.DatabaseRefs = []paasv1beta1.DatabaseRef{{Name: "A", DatabaseID: testDatabaseID, Key: paasv1beta1.DatabaseKeyURI}}
			in.SecretRefs = []paasv1beta1.SecretRef{secretRef("A", "api-key", 1)}
		},
		"name also in kv_refs": func(in *config.CreateInput) {
			in.KVRefs = []paasv1beta1.KVRef{{Name: "A", KVID: testKVID, Key: paasv1beta1.KVKeyURI}}
			in.SecretRefs = []paasv1beta1.SecretRef{secretRef("A", "api-key", 1)}
		},
		"more refs than one revision may hold": func(in *config.CreateInput) { in.SecretRefs = many },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			accessor := &fakeSecretAccessor{values: map[string]string{"api-key/1": "v", "other/1": "v"}}
			in := secretRefInput()
			mutate(&in)

			// Act
			_, store, err := createWithAccessor(t, accessor, in)

			// Assert
			require.ErrorIs(t, err, config.ErrInvalidArgument)
			require.Empty(t, accessor.calls)
			require.Empty(t, store.secrets)
		})
	}
}

func TestCreateConfigRevision_RejectsValuesThatCannotBeAnEnvironmentVariable(t *testing.T) {
	cases := map[string]string{"binary": "\xff\xfe" + secretSentinel, "nul byte": secretSentinel + "\x00"}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			accessor := &fakeSecretAccessor{values: map[string]string{"api-key/1": value}}

			// Act
			_, store, err := createWithAccessor(t, accessor, secretRefInput(secretRef("A", "api-key", 1)))

			// Assert
			require.ErrorIs(t, err, config.ErrInvalidArgument)
			require.NotContains(t, err.Error(), secretSentinel)
			require.Empty(t, store.secrets)
		})
	}
}

func TestCreateConfigRevision_BoundsTheSizeAfterResolvingSecretRefs(t *testing.T) {
	// Arrange: each name is its own copy of a 64 KiB value, and 9 of them pass 512 KiB.
	accessor := &fakeSecretAccessor{values: map[string]string{"big/1": strings.Repeat("a", 64*1024)}}
	refs := make([]paasv1beta1.SecretRef, 9)
	for i := range refs {
		refs[i] = secretRef(fmt.Sprintf("K%d", i), "big", 1)
	}

	// Act
	_, store, err := createWithAccessor(t, accessor, secretRefInput(refs...))

	// Assert
	require.ErrorIs(t, err, config.ErrInvalidArgument)
	require.Empty(t, store.secrets)
}

func TestCreateConfigRevision_SecretRefsWithoutASecretServiceAreUnavailable(t *testing.T) {
	// Act
	_, store, err := createWithAccessor(t, nil, secretRefInput(secretRef("A", "api-key", 1)))

	// Assert
	require.ErrorIs(t, err, config.ErrSecretServiceUnavailable)
	require.Empty(t, store.secrets)
}

type recordingPlatformClient struct {
	err     error
	subject []string
	got     *secretv1.AccessSecretVersionOnBehalfRequest
}

func (r *recordingPlatformClient) AccessSecretVersionOnBehalf(ctx context.Context, in *secretv1.AccessSecretVersionOnBehalfRequest, _ ...grpc.CallOption) (*secretv1.AccessSecretVersionResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	r.subject, r.got = md.Get("minerva-subject-authorization"), in
	if r.err != nil {
		return nil, r.err
	}
	return &secretv1.AccessSecretVersionResponse{Data: []byte(secretSentinel)}, nil
}

func TestPlatformSecretAccessor_ForwardsTheCallerAsTheSubject(t *testing.T) {
	// Arrange
	client := &recordingPlatformClient{}

	// Act
	got, err := config.NewPlatformSecretAccessor(client).AccessSecretVersion(context.Background(), testAuthorization, testProject, "api-key", 2)

	// Assert
	require.NoError(t, err)
	require.Equal(t, secretSentinel, string(got))
	require.Equal(t, []string{testAuthorization}, client.subject)
	require.Equal(t, testProject, client.got.GetProjectId())
	require.Equal(t, "api-key", client.got.GetSecretName())
	require.Equal(t, int32(2), client.got.GetVersion())
}

func TestPlatformSecretAccessor_KeepsTheStatusCode(t *testing.T) {
	client := &recordingPlatformClient{err: status.Error(codes.PermissionDenied, "no")}

	_, err := config.NewPlatformSecretAccessor(client).AccessSecretVersion(context.Background(), testAuthorization, testProject, "api-key", 1)

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestCreateConfigRevision_SecretRefsWithoutACallerTokenAreNotSentAnywhere(t *testing.T) {
	// Arrange
	accessor := &fakeSecretAccessor{values: map[string]string{"api-key/1": "v"}}
	in := secretRefInput(secretRef("A", "api-key", 1))
	in.Authorization = ""

	// Act
	_, store, err := createWithAccessor(t, accessor, in)

	// Assert
	require.ErrorIs(t, err, config.ErrSecretUnauthenticated)
	require.Empty(t, accessor.calls)
	require.Empty(t, store.secrets)
}
