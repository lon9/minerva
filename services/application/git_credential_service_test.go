package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/application"
)

const testGitCredentialID = "gcr-aaaaaaaaaa"

func newGitCredentialService(c client.Client) *application.GitCredentialService {
	return application.NewGitCredentialService(c, newDirectory())
}

func httpsTokenInput(mutate func(*application.GitCredentialCreateInput)) application.GitCredentialCreateInput {
	in := application.GitCredentialCreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, DisplayName: "github pat",
		Type: paasv1beta1.GitCredentialHTTPSToken, Host: "github.com",
		Secret: application.GitCredentialSecret{Username: "x-access-token", Token: "ghp_secret"},
	}
	if mutate != nil {
		mutate(&in)
	}
	return in
}

func sshKeyInput() application.GitCredentialCreateInput {
	return application.GitCredentialCreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, DisplayName: "deploy key",
		Type: paasv1beta1.GitCredentialSSHKey, Host: "git.example.com",
		Secret: application.GitCredentialSecret{
			SSHPrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n",
			KnownHosts:    "git.example.com ssh-ed25519 AAAAC3Nza",
		},
	}
}

func existingGitCredential(id string) *paasv1beta1.GitCredential {
	return &paasv1beta1.GitCredential{
		Name: id, Namespace: testNS, Labels: map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID},
		Spec: paasv1beta1.GitCredentialSpec{DisplayName: "pat", Type: paasv1beta1.GitCredentialHTTPSToken, Host: "github.com", SecretRef: id},
	}
}

func gitCredentialSecret(id string) *corev1.Secret {
	return &corev1.Secret{
		Name: id, Namespace: testNS,
		Data: map[string][]byte{paasv1beta1.GitSecretKeyUsername: []byte("u"), paasv1beta1.GitSecretKeyToken: []byte("t")},
	}
}

// --- CreateGitCredential ---

func TestGitCredentialService_Create_StoresMetadataInCRDAndValuesInSecret(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	gc, err := newGitCredentialService(c).CreateGitCredential(context.Background(), httpsTokenInput(nil))

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.GitCredential, gc.Name), "name %q", gc.Name)
	require.Equal(t, testNS, gc.Namespace)
	require.Equal(t, testProject, gc.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, gc.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, paasv1beta1.GitCredentialHTTPSToken, gc.Spec.Type)
	require.Equal(t, "github.com", gc.Spec.Host)
	require.Equal(t, gc.Name, gc.Spec.SecretRef)
	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: gc.Spec.SecretRef}, &secret))
	require.Equal(t, map[string][]byte{paasv1beta1.GitSecretKeyUsername: []byte("x-access-token"), paasv1beta1.GitSecretKeyToken: []byte("ghp_secret")}, secret.Data)
	require.Equal(t, gc.Name, secret.Labels[paasv1beta1.LabelGitCredentialID])
	require.Equal(t, corev1.SecretTypeOpaque, secret.Type)
	require.Len(t, secret.OwnerReferences, 1, "the CRD must own the Secret so deleting it collects the Secret")
}

func TestGitCredentialService_Create_SSHKeyStoresKeyAndKnownHosts(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	gc, err := newGitCredentialService(c).CreateGitCredential(context.Background(), sshKeyInput())

	// Assert
	require.NoError(t, err)
	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: gc.Spec.SecretRef}, &secret))
	require.Contains(t, string(secret.Data[paasv1beta1.GitSecretKeySSHKey]), "PRIVATE KEY")
	require.Equal(t, "git.example.com ssh-ed25519 AAAAC3Nza", string(secret.Data[paasv1beta1.GitSecretKeyKnownHosts]))
	require.NotContains(t, secret.Data, paasv1beta1.GitSecretKeyToken)
}

func TestGitCredentialService_Create_RejectsInvalidInputWithoutCreatingAnything(t *testing.T) {
	cases := map[string]func(*application.GitCredentialCreateInput){
		"empty display name":            func(in *application.GitCredentialCreateInput) { in.DisplayName = "" },
		"unknown type":                  func(in *application.GitCredentialCreateInput) { in.Type = "password" },
		"empty host":                    func(in *application.GitCredentialCreateInput) { in.Host = "" },
		"host with scheme":              func(in *application.GitCredentialCreateInput) { in.Host = "https://github.com" },
		"host with path":                func(in *application.GitCredentialCreateInput) { in.Host = "github.com/org" },
		"host with port":                func(in *application.GitCredentialCreateInput) { in.Host = "github.com:443" },
		"host with user":                func(in *application.GitCredentialCreateInput) { in.Host = "git@github.com" },
		"uppercase host":                func(in *application.GitCredentialCreateInput) { in.Host = "GitHub.com" },
		"missing token":                 func(in *application.GitCredentialCreateInput) { in.Secret.Token = "" },
		"missing username":              func(in *application.GitCredentialCreateInput) { in.Secret.Username = "" },
		"token with newline":            func(in *application.GitCredentialCreateInput) { in.Secret.Token = "a\nb" },
		"username with newline":         func(in *application.GitCredentialCreateInput) { in.Secret.Username = "a\nb" },
		"oversized token":               func(in *application.GitCredentialCreateInput) { in.Secret.Token = string(make([]byte, 5000)) },
		"ssh fields on an https token":  func(in *application.GitCredentialCreateInput) { in.Secret.SSHPrivateKey = "k" },
		"known hosts on an https token": func(in *application.GitCredentialCreateInput) { in.Secret.KnownHosts = "h" },
		"malformed environment id":      func(in *application.GitCredentialCreateInput) { in.EnvironmentID = "../x" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))

			// Act
			_, err := newGitCredentialService(c).CreateGitCredential(context.Background(), httpsTokenInput(mutate))

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
			var list paasv1beta1.GitCredentialList
			require.NoError(t, c.List(context.Background(), &list))
			require.Empty(t, list.Items)
		})
	}
}

func TestGitCredentialService_Create_SSHKeyRequiresKeyAndKnownHostsAndNoTokenFields(t *testing.T) {
	cases := map[string]func(*application.GitCredentialCreateInput){
		"missing key":          func(in *application.GitCredentialCreateInput) { in.Secret.SSHPrivateKey = "" },
		"not a private key":    func(in *application.GitCredentialCreateInput) { in.Secret.SSHPrivateKey = "hello" },
		"missing known hosts":  func(in *application.GitCredentialCreateInput) { in.Secret.KnownHosts = "" },
		"token on an ssh key":  func(in *application.GitCredentialCreateInput) { in.Secret.Token = "t" },
		"username on ssh key":  func(in *application.GitCredentialCreateInput) { in.Secret.Username = "u" },
		"oversized known host": func(in *application.GitCredentialCreateInput) { in.Secret.KnownHosts = string(make([]byte, 10000)) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))
			in := sshKeyInput()
			mutate(&in)

			// Act
			_, err := newGitCredentialService(c).CreateGitCredential(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestGitCredentialService_Create_ReportsNamespaceNotReadyAndCreatesNothing(t *testing.T) {
	// Arrange: no Environment CRD yet
	c := newClient(t)

	// Act
	_, err := newGitCredentialService(c).CreateGitCredential(context.Background(), httpsTokenInput(nil))

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.True(t, errors.As(err, &notReady), "got %v", err)
	var secrets corev1.SecretList
	require.NoError(t, c.List(context.Background(), &secrets))
	require.Empty(t, secrets.Items)
}

func TestGitCredentialService_Create_RefusesBeyondThePerEnvironmentLimit(t *testing.T) {
	// Arrange
	objs := []client.Object{readyEnvironment(testProject)}
	for range application.MaxGitCredentialsPerEnvironment {
		objs = append(objs, existingGitCredential(workloadid.New(workloadid.GitCredential)))
	}
	c := newClient(t, objs...)

	// Act
	_, err := newGitCredentialService(c).CreateGitCredential(context.Background(), httpsTokenInput(nil))

	// Assert
	require.ErrorIs(t, err, application.ErrTooManyGitCredentials)
}

func TestGitCredentialService_Create_RemovesTheCRDWhenTheSecretCannotBeWritten(t *testing.T) {
	// Arrange
	boom := errors.New("secret write refused")
	scheme := newClient(t).Scheme()
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(readyEnvironment(testProject)).
		WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*corev1.Secret); ok {
				return boom
			}
			return cl.Create(ctx, obj, opts...)
		}}).Build()

	// Act
	_, err := newGitCredentialService(c).CreateGitCredential(context.Background(), httpsTokenInput(nil))

	// Assert
	require.ErrorIs(t, err, boom)
	var list paasv1beta1.GitCredentialList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items, "a GitCredential without values must not be left behind")
}

// --- Get / List ---

func TestGitCredentialService_Get_ReturnsMetadataOnly(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingGitCredential(testGitCredentialID), gitCredentialSecret(testGitCredentialID))

	// Act
	gc, err := newGitCredentialService(c).GetGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testGitCredentialID, gc.Name)
}

func TestGitCredentialService_Get_ReportsMissingAndForeignEnvironmentsAsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment("other-project"), existingGitCredential(testGitCredentialID))
	s := newGitCredentialService(c)

	// Act
	_, missingErr := newGitCredentialService(newClient(t, readyEnvironment(testProject))).GetGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)
	_, foreignErr := s.GetGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)

	// Assert
	require.ErrorIs(t, missingErr, application.ErrGitCredentialNotFound)
	require.ErrorIs(t, foreignErr, application.ErrGitCredentialNotFound)
}

func TestGitCredentialService_Get_RejectsMalformedID(t *testing.T) {
	// Act
	_, err := newGitCredentialService(newClient(t, readyEnvironment(testProject))).GetGitCredential(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestGitCredentialService_List_PagesInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingGitCredential("gcr-cccccccccc"), existingGitCredential("gcr-aaaaaaaaaa"), existingGitCredential("gcr-bbbbbbbbbb"))
	s := newGitCredentialService(c)

	// Act
	first, token, err := s.ListGitCredentials(context.Background(), testProject, testEnvID, 2, "")
	require.NoError(t, err)
	second, next, err := s.ListGitCredentials(context.Background(), testProject, testEnvID, 2, token)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"gcr-aaaaaaaaaa", "gcr-bbbbbbbbbb"}, []string{first[0].Name, first[1].Name})
	require.Equal(t, "gcr-cccccccccc", second[0].Name)
	require.Empty(t, next)
}

func TestGitCredentialService_List_ForEnvironmentWithoutCRDIsEmptyAndForeignEnvironmentIsNotFound(t *testing.T) {
	// Act
	items, _, err := newGitCredentialService(newClient(t)).ListGitCredentials(context.Background(), testProject, testEnvID, 0, "")
	_, _, foreignErr := newGitCredentialService(newClient(t, readyEnvironment("other-project"))).ListGitCredentials(context.Background(), testProject, testEnvID, 0, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, items)
	require.ErrorIs(t, foreignErr, envensure.ErrEnvironmentNotFound)
}

// --- DeleteGitCredential ---

func TestGitCredentialService_Delete_RemovesTheCRDAndLeavesTheSecretToGarbageCollection(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingGitCredential(testGitCredentialID), gitCredentialSecret(testGitCredentialID))

	// Act
	err := newGitCredentialService(c).DeleteGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)

	// Assert
	require.NoError(t, err)
	err = c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testGitCredentialID}, &paasv1beta1.GitCredential{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestGitCredentialService_Delete_RefusesWhileAnApplicationAutoBuildUsesIt(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.AutoBuild = &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://github.com/o/r.git", Branch: "main", CredentialRef: testGitCredentialID}
	c := newClient(t, readyEnvironment(testProject), existingGitCredential(testGitCredentialID), gitCredentialSecret(testGitCredentialID), app)

	// Act
	err := newGitCredentialService(c).DeleteGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)

	// Assert
	require.ErrorIs(t, err, application.ErrGitCredentialInUse)
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testGitCredentialID}, &corev1.Secret{}))
}

func TestGitCredentialService_Delete_RefusesWhileARetainedBuildUsesIt(t *testing.T) {
	// Arrange
	b := &paasv1beta1.Build{
		Name: "bld-aaaaaaaaaa", Namespace: testNS,
		Spec: paasv1beta1.BuildSpec{Source: paasv1beta1.BuildSource{Git: &paasv1beta1.GitSource{URL: "https://github.com/o/r.git", CredentialRef: testGitCredentialID}}},
	}
	c := newClient(t, readyEnvironment(testProject), existingGitCredential(testGitCredentialID), b)

	// Act
	err := newGitCredentialService(c).DeleteGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)

	// Assert
	require.ErrorIs(t, err, application.ErrGitCredentialInUse)
}

func TestGitCredentialService_Delete_UnknownCredentialIsNotFound(t *testing.T) {
	// Act
	err := newGitCredentialService(newClient(t, readyEnvironment(testProject))).DeleteGitCredential(context.Background(), testProject, testEnvID, testGitCredentialID)

	// Assert
	require.ErrorIs(t, err, application.ErrGitCredentialNotFound)
}
