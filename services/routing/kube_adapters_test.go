package routing

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/routingrepo"
)

type fixedClients struct{ c client.Client }

func (f fixedClients) Client(clusterID string) (client.Client, error) {
	if clusterID != "cluster-a" {
		return nil, ErrTargetNotFound
	}
	return f.c, nil
}

func kubeClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.CustomDomain{}).Build()
}

func envObject(projectID string) *paasv1beta1.Environment {
	return &paasv1beta1.Environment{
		Name: paasv1beta1.NamespaceName(svcEnv),
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: svcEnv},
	}
}

func appObject(kind paasv1beta1.ApplicationKind, hostname string) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Namespace: paasv1beta1.NamespaceName(svcEnv), Name: svcApp,
		Spec:   paasv1beta1.ApplicationSpec{Kind: kind},
		Status: paasv1beta1.ApplicationStatus{Hostname: hostname},
	}
}

func appDirectory(c client.Client) *KubeTargetDirectory {
	return &KubeTargetDirectory{Clusters: fakeClusters{id: "cluster-a"}, Kube: fixedClients{c}}
}

func TestKubeTargetDirectory_ReturnsTheDefaultHostnameOfAWebApplication(t *testing.T) {
	// Arrange
	dir := appDirectory(kubeClient(t, envObject(svcProject), appObject(paasv1beta1.ApplicationKindWeb, "web-abc.apps.example.test")))

	// Act
	info, err := dir.Lookup(context.Background(), svcProject, svcEnv, appTarget(svcApp))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "web-abc.apps.example.test", info.Hostname)
}

func TestKubeTargetDirectory_RejectsWhatCannotServeADomain(t *testing.T) {
	tests := map[string]struct {
		objs []client.Object
		want error
	}{
		"missing application": {[]client.Object{envObject(svcProject)}, ErrTargetNotFound},
		"missing environment": {[]client.Object{appObject(paasv1beta1.ApplicationKindWeb, "h")}, ErrTargetNotFound},
		"environment of another project": {
			[]client.Object{envObject("99999999-9999-9999-9999-999999999999"), appObject(paasv1beta1.ApplicationKindWeb, "h")},
			ErrTargetNotFound,
		},
		"worker":                           {[]client.Object{envObject(svcProject), appObject(paasv1beta1.ApplicationKindWorker, "")}, ErrNotWebApplication},
		"default hostname not yet claimed": {[]client.Object{envObject(svcProject), appObject(paasv1beta1.ApplicationKindWeb, "")}, ErrInvalidState},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := appDirectory(kubeClient(t, tc.objs...))

			// Act
			_, err := dir.Lookup(context.Background(), svcProject, svcEnv, appTarget(svcApp))

			// Assert
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func fnObject(hostname string) *paasv1beta1.Function {
	return &paasv1beta1.Function{
		Namespace: paasv1beta1.NamespaceName(svcEnv), Name: "fn-aaaaaaaaaa",
		Status: paasv1beta1.FunctionStatus{Hostname: hostname},
	}
}

func TestKubeTargetDirectory_ResolvesAFunctionsDefaultHostname(t *testing.T) {
	tests := map[string]struct {
		objs []client.Object
		want string
		err  error
	}{
		"found":                    {[]client.Object{envObject(svcProject), fnObject("fn-x.apps.example.test")}, "fn-x.apps.example.test", nil},
		"missing function":         {[]client.Object{envObject(svcProject)}, "", ErrTargetNotFound},
		"hostname not yet claimed": {[]client.Object{envObject(svcProject), fnObject("")}, "", ErrInvalidState},
		"environment of another project": {
			[]client.Object{envObject("99999999-9999-9999-9999-999999999999"), fnObject("h")}, "", ErrTargetNotFound,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := appDirectory(kubeClient(t, tc.objs...))

			// Act
			info, err := dir.Lookup(context.Background(), svcProject, svcEnv, fnTarget("fn-aaaaaaaaaa"))

			// Assert
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, tc.want, info.Hostname)
		})
	}
}

func verifiedDomain() routingrepo.CustomDomain {
	return routingrepo.CustomDomain{
		ID: "33333333-3333-3333-3333-333333333331", ProjectID: svcProject, EnvironmentID: svcEnv,
		TargetKind: routingrepo.TargetKindApplication, TargetID: svcApp, ClusterID: "cluster-a", Hostname: "www.example.com",
	}
}

func getCRD(t *testing.T, c client.Client, d routingrepo.CustomDomain) (paasv1beta1.CustomDomain, error) {
	t.Helper()
	var got paasv1beta1.CustomDomain
	err := c.Get(context.Background(), types.NamespacedName{Namespace: paasv1beta1.NamespaceName(d.EnvironmentID), Name: CustomDomainObjectName(d.ID)}, &got)
	return got, err
}

func TestKubeRealizer_RealizeCreatesTheCustomDomainAndIsIdempotent(t *testing.T) {
	// Arrange
	c := kubeClient(t)
	r := &KubeRealizer{Kube: fixedClients{c}}
	d := verifiedDomain()

	// Act
	require.NoError(t, r.Realize(context.Background(), d))
	require.NoError(t, r.Realize(context.Background(), d))
	got, err := getCRD(t, c, d)

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.CustomDomainSpec{ProjectID: svcProject, Hostname: "www.example.com", TargetRef: paasv1beta1.CustomDomainTargetRef{Kind: "Application", Name: svcApp}}, got.Spec)
}

func TestKubeRealizer_UnrealizeDeletesTheCustomDomainAndToleratesAMissingOne(t *testing.T) {
	// Arrange
	c := kubeClient(t)
	r := &KubeRealizer{Kube: fixedClients{c}}
	d := verifiedDomain()
	require.NoError(t, r.Realize(context.Background(), d))

	// Act
	require.NoError(t, r.Unrealize(context.Background(), d))
	require.NoError(t, r.Unrealize(context.Background(), d))
	_, err := getCRD(t, c, d)

	// Assert
	require.True(t, apierrors.IsNotFound(err))
}

func TestKubeCertificateReader_ReadsNotAfterFromTheCRDStatus(t *testing.T) {
	// Arrange
	c := kubeClient(t)
	d := verifiedDomain()
	reader := &KubeCertificateReader{Kube: fixedClients{c}}
	notAfter := metav1.NewTime(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))

	// Act
	beforeCRD, err1 := reader.CertificateNotAfter(context.Background(), d)
	require.NoError(t, (&KubeRealizer{Kube: fixedClients{c}}).Realize(context.Background(), d))
	beforeCert, err2 := reader.CertificateNotAfter(context.Background(), d)
	crd, err := getCRD(t, c, d)
	require.NoError(t, err)
	crd.Status.Certificate = &paasv1beta1.CustomDomainCertificate{NotAfter: &notAfter}
	require.NoError(t, c.Status().Update(context.Background(), &crd))
	issued, err3 := reader.CertificateNotAfter(context.Background(), d)

	// Assert
	require.NoError(t, err1)
	require.NoError(t, err2)
	require.NoError(t, err3)
	require.Nil(t, beforeCRD)
	require.Nil(t, beforeCert)
	require.NotNil(t, issued)
	require.True(t, issued.Equal(notAfter.Time))
}

func TestKubeRealizationReader_ReportsExistenceAndReadiness(t *testing.T) {
	// Arrange
	c := kubeClient(t)
	d := verifiedDomain()
	reader := &KubeRealizationReader{Kube: fixedClients{c}}
	ctx := context.Background()

	// Act / Assert: no CRD yet
	missing, err := reader.Realization(ctx, d)
	require.NoError(t, err)
	require.Equal(t, Realization{}, missing)

	// Act / Assert: CRD without conditions
	require.NoError(t, (&KubeRealizer{Kube: fixedClients{c}}).Realize(ctx, d))
	fresh, err := reader.Realization(ctx, d)
	require.NoError(t, err)
	require.Equal(t, Realization{Exists: true}, fresh)

	// Act / Assert: only the certificate is ready
	crd, err := getCRD(t, c, d)
	require.NoError(t, err)
	crd.Status.Conditions = []metav1.Condition{
		{Type: paasv1beta1.ConditionCertificateReady, Status: metav1.ConditionTrue, ObservedGeneration: crd.Generation, Reason: "Issued", LastTransitionTime: metav1.Now()},
		{Type: paasv1beta1.ConditionRouteReady, Status: metav1.ConditionFalse, ObservedGeneration: crd.Generation, Reason: "CertificateNotReady", LastTransitionTime: metav1.Now()},
	}
	require.NoError(t, c.Status().Update(ctx, &crd))
	half, err := reader.Realization(ctx, d)
	require.NoError(t, err)
	require.Equal(t, Realization{Exists: true}, half)

	// Act / Assert: a false certificate condition for the current generation explains why
	crd.Status.Conditions[0] = metav1.Condition{Type: paasv1beta1.ConditionCertificateReady, Status: metav1.ConditionFalse, ObservedGeneration: crd.Generation, Reason: "Failed", Message: "order errored", LastTransitionTime: metav1.Now()}
	require.NoError(t, c.Status().Update(ctx, &crd))
	failing, err := reader.Realization(ctx, d)
	require.NoError(t, err)
	require.Equal(t, Realization{Exists: true, FailureMessage: "order errored"}, failing)
	crd.Status.Conditions[0] = metav1.Condition{Type: paasv1beta1.ConditionCertificateReady, Status: metav1.ConditionTrue, ObservedGeneration: crd.Generation, Reason: "Issued", LastTransitionTime: metav1.Now()}
	require.NoError(t, c.Status().Update(ctx, &crd))

	// Act / Assert: both ready for the current generation
	crd.Status.Conditions[1].Status = metav1.ConditionTrue
	require.NoError(t, c.Status().Update(ctx, &crd))
	ready, err := reader.Realization(ctx, d)
	require.NoError(t, err)
	require.Equal(t, Realization{Exists: true, Ready: true}, ready)

	// Act / Assert: conditions observed for an older generation do not count
	crd.Generation++
	require.NoError(t, c.Update(ctx, &crd))
	stale, err := reader.Realization(ctx, d)
	require.NoError(t, err)
	require.Equal(t, Realization{Exists: true}, stale)
}

func TestKubeRealizationReader_ReportsTheCertificateExpiry(t *testing.T) {
	// Arrange
	c := kubeClient(t)
	d := verifiedDomain()
	ctx := context.Background()
	require.NoError(t, (&KubeRealizer{Kube: fixedClients{c}}).Realize(ctx, d))
	crd, err := getCRD(t, c, d)
	require.NoError(t, err)
	notAfter := metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	crd.Status.Certificate = &paasv1beta1.CustomDomainCertificate{NotAfter: &notAfter}
	require.NoError(t, c.Status().Update(ctx, &crd))

	// Act
	got, err := (&KubeRealizationReader{Kube: fixedClients{c}}).Realization(ctx, d)

	// Assert
	require.NoError(t, err)
	require.NotNil(t, got.NotAfter)
	require.True(t, got.NotAfter.Equal(notAfter.Time))
}

func TestKubeRealizer_RealizeKeepsTheFunctionKindInTheTargetRef(t *testing.T) {
	c := kubeClient(t)
	r := &KubeRealizer{Kube: fixedClients{c}}
	d := verifiedDomain()
	d.TargetKind, d.TargetID = routingrepo.TargetKindFunction, "fn-aaaaaaaaaa"

	require.NoError(t, r.Realize(context.Background(), d))
	got, err := getCRD(t, c, d)

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.CustomDomainTargetRef{Kind: "Function", Name: "fn-aaaaaaaaaa"}, got.Spec.TargetRef)
}
