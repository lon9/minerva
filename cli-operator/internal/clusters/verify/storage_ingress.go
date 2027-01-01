package verify

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/clusterprobe"
)

const (
	volumeNamespacePrefix = systemNamespacePrefix + "volume-"
	volumeClaimName       = "verify-volume"
	volumeMountPath       = "/data"
	volumeSize            = "1Gi"
	// entranceTimeout bounds one attempt to reach the tenants' entry point.
	entranceTimeout = 15 * time.Second
)

// checkVolume writes to a claim of the default StorageClass, which the
// components keep their data in. It uses a Namespace of its own: the quota of a
// test Environment allows no claim. A volume that its StorageClass retains stays
// after the claim is gone. target is nil unless composition.cluster passed.
func checkVolume(ctx context.Context, target *Target, opts Options, run testRun) preflight.Check {
	return podCheck("storage-ingress.volume", target, opts,
		"a Pod wrote to and read back a claim of the default StorageClass; the class of a tenant's database is not tried",
		func() error { return writeToVolume(ctx, *target, opts, run) })
}

func writeToVolume(ctx context.Context, target Target, opts Options, run testRun) (err error) {
	if run.err != nil {
		return run.err
	}
	probes := []clusterprobe.Probe{{Name: "volume", Type: clusterprobe.TypeWrite, Address: volumeMountPath,
		Expect: clusterprobe.ExpectOpen}}
	pod, err := clientPod(opts.ProbeImage, probes)
	if err != nil {
		return err
	}
	// As to-platform.system: a component's volume, not a tenant's.
	pod.Spec.RuntimeClassName = nil
	group := int64(probeUserID)
	pod.Spec.SecurityContext.FSGroup = &group
	pod.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{
		PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: volumeClaimName}}}}
	pod.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "data", MountPath: volumeMountPath}}

	defer func() { err = errors.Join(err, run.remove(ctx, target, opts)) }()
	namespace := volumeNamespacePrefix + run.id[:8]
	if err := createNamespace(ctx, target, opts, namespace, run.id); err != nil {
		return err
	}
	if err := createClaim(ctx, target, opts, namespace); err != nil {
		return err
	}
	return probeWith(ctx, target, opts, namespace, pod, probes)
}

func createClaim(ctx context.Context, target Target, opts Options, namespace string) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: volumeClaimName},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(volumeSize)}},
		},
	}
	if _, err := target.Kube.CoreV1().PersistentVolumeClaims(namespace).Create(bounded, claim, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create the PersistentVolumeClaim %s/%s: %w", namespace, volumeClaimName, err)
	}
	return nil
}

// HTTPSEntrance connects to https://host/ as a tenant's client would, verifying
// the certificate with roots, nil being the system's, and returns the status of
// whatever answers. dial may be nil.
func HTTPSEntrance(roots *x509.CertPool,
	dial func(ctx context.Context, network, address string) (net.Conn, error)) func(context.Context, string) (string, error) {
	client := &http.Client{
		// No proxy: it would resolve the name and connect in this machine's place.
		Transport: &http.Transport{
			DialContext:       dial,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context, host string) (string, error) {
		bounded, cancel := context.WithTimeout(ctx, entranceTimeout)
		defer cancel()
		request, err := http.NewRequestWithContext(bounded, http.MethodGet, "https://"+host+"/", nil)
		if err != nil {
			return "", fmt.Errorf("request to %s: %w", host, err)
		}
		response, err := client.Do(request)
		if err != nil {
			return "", err
		}
		if err := response.Body.Close(); err != nil {
			return "", fmt.Errorf("close the answer of %s: %w", host, err)
		}
		return fmt.Sprintf("HTTP %d", response.StatusCode), nil
	}
}

// checkEntrance tries the tenants' entry point from the machine verify runs on,
// which is outside the cluster, with a name that only the wildcard record and
// certificate of this cluster cover. No Application has that name, so any answer
// passes. It needs no Pod and creates nothing.
func checkEntrance(ctx context.Context, clusterID, tenantDomain string, opts Options, run testRun,
	deps Deps) preflight.Check {
	check := preflight.Check{Name: "storage-ingress.entrance", Status: preflight.StatusFail}
	host := fmt.Sprintf("verify-%s.%s.apps.%s", run.id[:8], clusterID, tenantDomain)
	waiting, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	var answer string
	err := WaitFor(waiting, opts.Interval, func(ctx context.Context) error {
		var err error
		answer, err = deps.Entrance(ctx, host)
		return err
	})
	if err != nil {
		check.Detail = fmt.Sprintf("https://%s: %s", host, strings.ReplaceAll(err.Error(), "\n", "; "))
		return check
	}
	check.Status = preflight.StatusPass
	check.Detail = fmt.Sprintf("https://%s resolves, has a publicly trusted certificate and answers %s from this machine; "+
		"no Application is reached", host, answer)
	return check
}
