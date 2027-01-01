package verify

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/clusterprobe"
)

// systemNamespacePrefix names the Namespace verify makes for the probes of the
// cluster's own components: one with no tenant policy.
const systemNamespacePrefix = "minerva-verify-"

// checkToPlatform tries the Platform's entrances from the cluster, each as the
// one that uses it: the workload entry point as the system's controllers, from
// a Namespace with no tenant policy, and the public names as a tenant, from a
// test Environment. A pass means that the name resolves, the network lets the
// connection through and the server's certificate verifies. Routes, client
// certificates and tokens are not tried. target is nil unless
// composition.cluster passed.
//
// The Platform's apiserver is not tried: the cluster's apiserver connects to it,
// not a Pod, and identity.audience sees that it verifies a Platform token.
func checkToPlatform(ctx context.Context, platform clusterconfig.Platform, target *Target, opts Options,
	run testRun) preflight.Report {
	var workload, public []clusterprobe.Probe
	for _, entrance := range clustervalues.PlatformEntrances(clustervalues.Dedicated{Storage: platform.Storage != nil, NATS: platform.NATS != nil}) {
		address := entrance.Address(platform.Domain)
		probe := clusterprobe.Probe{Name: entrance.Name, Type: clusterprobe.TypeTLS, Address: address,
			Expect: clusterprobe.ExpectOpen}
		if entrance.Workload {
			probe.Roots = clusterprobe.RootsPlatform
			workload = append(workload, probe)
		} else {
			public = append(public, probe)
		}
	}
	return preflight.Report{
		podCheck("to-platform.system", target, opts,
			fmt.Sprintf("a Pod with no tenant policy completes TLS with all %d names of the workload entry point under "+
				"the cluster's %s; routes, client certificates and tokens are not tried",
				len(workload), clustervalues.PlatformCAConfigMap),
			func() error { return probeAsSystem(ctx, *target, opts, run, workload) }),
		podCheck("to-platform.tenant", target, opts,
			fmt.Sprintf("a tenant Pod completes TLS with all %d public names, whose certificates are publicly trusted; "+
				"requests and credentials are not tried", len(public)),
			func() error { return probeAsTenant(ctx, *target, opts, run, public) }),
	}
}

// podCheck runs probe unless there is no image to run or no cluster to run it
// in.
func podCheck(name string, target *Target, opts Options, passed string, probe func() error) preflight.Check {
	check := preflight.Check{Name: name, Status: preflight.StatusFail}
	switch {
	case opts.ProbeImage == "":
		check.Status = preflight.StatusSkip
		check.Detail = "not checked: pass --probe-image to run test Pods in the cluster"
	case target == nil:
		check.Detail = "not checked: composition.cluster failed"
	default:
		if err := probe(); err != nil {
			check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		} else {
			check.Status, check.Detail = preflight.StatusPass, passed
		}
	}
	return check
}

func probeAsSystem(ctx context.Context, target Target, opts Options, run testRun,
	probes []clusterprobe.Probe) (err error) {
	if run.err != nil {
		return run.err
	}
	ca, err := deliveredPlatformCA(ctx, target, opts)
	if err != nil {
		return err
	}
	pod, err := clientPod(opts.ProbeImage, probes)
	if err != nil {
		return err
	}
	// The controllers run under the cluster's default runtime, not gVisor.
	pod.Spec.RuntimeClassName = nil
	pod.Spec.Containers[0].Env = append(pod.Spec.Containers[0].Env,
		corev1.EnvVar{Name: clusterprobe.EnvPlatformCA, Value: ca})

	defer func() { err = errors.Join(err, run.remove(ctx, target, opts)) }()
	namespace := systemNamespacePrefix + run.id[:8]
	if err := createNamespace(ctx, target, opts, namespace, run.id); err != nil {
		return err
	}
	return probeWith(ctx, target, opts, namespace, pod, probes)
}

func probeAsTenant(ctx context.Context, target Target, opts Options, run testRun,
	probes []clusterprobe.Probe) (err error) {
	if run.err != nil {
		return run.err
	}
	if err := checkRuntimeClass(ctx, target, opts); err != nil {
		return err
	}
	pod, err := clientPod(opts.ProbeImage, probes)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, run.remove(ctx, target, opts)) }()
	env := newTestEnvironment(run.id)
	if err := target.Resources.Create(ctx, env.environment); err != nil {
		return fmt.Errorf("create the test Environment %s: %w", env.environment.Name, err)
	}
	if err := waitReady(ctx, target, opts, env); err != nil {
		return err
	}
	return probeWith(ctx, target, opts, env.namespace(), pod, probes)
}

func probeWith(ctx context.Context, target Target, opts Options, namespace string, pod *corev1.Pod,
	probes []clusterprobe.Probe) error {
	if err := createPod(ctx, target, opts, namespace, pod); err != nil {
		return err
	}
	message, err := waitForResults(ctx, target, opts, namespace)
	if err != nil {
		return err
	}
	return judge(probes, message)
}

func createNamespace(ctx context.Context, target Target, opts Options, name, runID string) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{LabelVerifyRun: runID}}}
	if _, err := target.Kube.CoreV1().Namespaces().Create(bounded, namespace, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create the namespace %s: %w", name, err)
	}
	return nil
}

// deliveredPlatformCA is the CA the cluster's controllers verify the workload
// entry point with. Each reads the ConfigMap of its own Namespace, so all must
// hold the same one.
func deliveredPlatformCA(ctx context.Context, target Target, opts Options) (string, error) {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	var ca, first string
	var problems []error
	for _, namespace := range clustervalues.PlatformCANamespaces() {
		name := namespace + "/" + clustervalues.PlatformCAConfigMap
		configMap, err := target.Kube.CoreV1().ConfigMaps(namespace).Get(bounded, clustervalues.PlatformCAConfigMap,
			metav1.GetOptions{})
		switch {
		case err != nil:
			problems = append(problems, fmt.Errorf("get the ConfigMap %s: %w", name, err))
		case configMap.Data[clustervalues.PlatformCAKey] == "":
			problems = append(problems, fmt.Errorf("the ConfigMap %s has no %s", name, clustervalues.PlatformCAKey))
		case first == "":
			ca, first = configMap.Data[clustervalues.PlatformCAKey], name
		case configMap.Data[clustervalues.PlatformCAKey] != ca:
			problems = append(problems, fmt.Errorf("the ConfigMap %s holds another CA than %s", name, first))
		}
	}
	return ca, errors.Join(problems...)
}
