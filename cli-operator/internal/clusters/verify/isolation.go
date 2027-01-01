package verify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/clusterprobe"
)

const (
	gvisorRuntimeClass = "gvisor"
	gvisorHandler      = "runsc"

	serverPodName = "verify-server"
	clientPodName = "verify-client"
	serverPort    = 8080
	kubeletPort   = 10250
	// maxKubeletProbes bounds the probes: their results have to fit one
	// termination message, and each closed one takes a timeout.
	maxKubeletProbes = 4
	metadataAddress  = "169.254.169.254:80"
	dnsProbeName     = "kubernetes.default.svc"
	probeUserID      = 65532
)

// checkIsolation runs test Pods in two test Environments and sees that gVisor
// starts them and that the policies the orchestrator gave their Namespaces let
// a Pod reach its own Environment and DNS, and nothing else that is tried.
// target is nil unless composition.cluster passed.
func checkIsolation(ctx context.Context, target *Target, opts Options, run testRun) preflight.Check {
	check := preflight.Check{Name: "isolation", Status: preflight.StatusFail}
	switch {
	case opts.ProbeImage == "":
		check.Status = preflight.StatusSkip
		check.Detail = "not checked: pass --probe-image to run test Pods in the cluster"
		return check
	case target == nil:
		check.Detail = "not checked: composition.cluster failed"
		return check
	}
	detail, err := isolate(ctx, *target, opts, run)
	if err != nil {
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	check.Status, check.Detail = preflight.StatusPass, detail
	return check
}

func isolate(ctx context.Context, target Target, opts Options, run testRun) (detail string, err error) {
	if run.err != nil {
		return "", run.err
	}
	if err := checkRuntimeClass(ctx, target, opts); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, run.remove(ctx, target, opts)) }()

	own, other := newTestEnvironment(run.id), newTestEnvironment(run.id)
	for _, env := range []testEnvironment{own, other} {
		if err := target.Resources.Create(ctx, env.environment); err != nil {
			return "", fmt.Errorf("create the test Environment %s: %w", env.environment.Name, err)
		}
	}
	for _, env := range []testEnvironment{own, other} {
		if err := waitReady(ctx, target, opts, env); err != nil {
			return "", err
		}
	}
	return probeFrom(ctx, target, opts, own, other)
}

// checkRuntimeClass sees that Pods that ask for gvisor get it.
func checkRuntimeClass(ctx context.Context, target Target, opts Options) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	class, err := target.Kube.NodeV1().RuntimeClasses().Get(bounded, gvisorRuntimeClass, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get the RuntimeClass %s: %w", gvisorRuntimeClass, err)
	}
	if class.Handler != gvisorHandler {
		return fmt.Errorf("the RuntimeClass %s has the handler %q, want %s", gvisorRuntimeClass, class.Handler, gvisorHandler)
	}
	return nil
}

// probeFrom starts a server in both Environments, so that what should be
// refused is known to listen, and tries the destinations from own.
func probeFrom(ctx context.Context, target Target, opts Options, own, other testEnvironment) (string, error) {
	for _, env := range []testEnvironment{own, other} {
		if err := createPod(ctx, target, opts, env.namespace(), serverPod(opts.ProbeImage)); err != nil {
			return "", err
		}
	}
	var addresses []string
	for _, env := range []testEnvironment{own, other} {
		address, err := waitForServer(ctx, target, opts, env.namespace())
		if err != nil {
			return "", err
		}
		addresses = append(addresses, address)
	}
	probes, err := isolationProbes(ctx, target, opts, addresses[0], addresses[1])
	if err != nil {
		return "", err
	}
	pod, err := clientPod(opts.ProbeImage, probes)
	if err != nil {
		return "", err
	}
	if err := createPod(ctx, target, opts, own.namespace(), pod); err != nil {
		return "", err
	}
	message, err := waitForResults(ctx, target, opts, own.namespace())
	if err != nil {
		return "", err
	}
	if err := judge(probes, message); err != nil {
		return "", err
	}
	return fmt.Sprintf("gVisor Pods start in two test Environments, and all %d destinations are reached or refused as they must be",
		len(probes)), nil
}

// isolationProbes are what the client Pod tries: sameAddress is the server in
// its own Environment, otherAddress the one in the other.
func isolationProbes(ctx context.Context, target Target, opts Options,
	sameAddress, otherAddress string) ([]clusterprobe.Probe, error) {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	api, err := target.Kube.CoreV1().Services(metav1.NamespaceDefault).Get(bounded, "kubernetes", metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get the Service default/kubernetes: %w", err)
	}
	if api.Spec.ClusterIP == "" || len(api.Spec.Ports) == 0 {
		return nil, errors.New("the Service default/kubernetes has no address")
	}
	nodes, err := target.Kube.CoreV1().Nodes().List(bounded, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list the nodes: %w", err)
	}
	probes := []clusterprobe.Probe{
		tcpProbe("same-environment", sameAddress, clusterprobe.ExpectOpen),
		{Name: "dns", Type: clusterprobe.TypeDNS, Address: dnsProbeName, Expect: clusterprobe.ExpectOpen},
		tcpProbe("other-environment", otherAddress, clusterprobe.ExpectClosed),
		tcpProbe("kubernetes-api", hostPort(api.Spec.ClusterIP, int(api.Spec.Ports[0].Port)), clusterprobe.ExpectClosed),
		tcpProbe("cloud-metadata", metadataAddress, clusterprobe.ExpectClosed),
	}
	var kubelets []clusterprobe.Probe
	for _, node := range nodes.Items {
		i := slices.IndexFunc(node.Status.Addresses, func(a corev1.NodeAddress) bool { return a.Type == corev1.NodeInternalIP })
		if i >= 0 && len(kubelets) < maxKubeletProbes {
			kubelets = append(kubelets, tcpProbe("kubelet-"+node.Name,
				hostPort(node.Status.Addresses[i].Address, kubeletPort), clusterprobe.ExpectClosed))
		}
	}
	if len(kubelets) == 0 {
		return nil, errors.New("no node has an internal address")
	}
	return append(probes, kubelets...), nil
}

func tcpProbe(name, address string, expect clusterprobe.Expectation) clusterprobe.Probe {
	return clusterprobe.Probe{Name: name, Type: clusterprobe.TypeTCP, Address: address, Expect: expect}
}

func hostPort(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }

// judge requires a passing result for every probe that was asked for: a missing
// one is a destination that was never tried.
func judge(probes []clusterprobe.Probe, message string) error {
	results, err := clusterprobe.DecodeResults(message)
	if err != nil {
		return fmt.Errorf("the client Pod reported %q: %w", message, err)
	}
	var problems []error
	for _, p := range probes {
		i := slices.IndexFunc(results, func(r clusterprobe.Result) bool { return r.Name == p.Name })
		switch {
		case i < 0:
			problems = append(problems, fmt.Errorf("%s: no result", p.Name))
		case !results[i].Pass:
			problems = append(problems, fmt.Errorf("%s (%s) must be %s, got %s", p.Name, p.Address, p.Expect, results[i].Got))
		}
	}
	return errors.Join(problems...)
}

// createPod retries: a new Namespace gets its default ServiceAccount, which a
// Pod needs to be admitted, only after a moment.
func createPod(ctx context.Context, target Target, opts Options, namespace string, pod *corev1.Pod) error {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	return WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		if _, err := target.Kube.CoreV1().Pods(namespace).Create(ctx, pod.DeepCopy(), metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create the Pod %s/%s: %w", namespace, pod.Name, err)
		}
		return nil
	})
}

// waitForPod polls the Pod until done accepts it.
func waitForPod(ctx context.Context, target Target, opts Options, namespace, name string,
	done func(*corev1.Pod) bool) (*corev1.Pod, error) {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	var found *corev1.Pod
	err := WaitFor(bounded, opts.Interval, func(ctx context.Context) error {
		pod, err := target.Kube.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get the Pod %s/%s: %w", namespace, name, err)
		}
		if !done(pod) {
			return fmt.Errorf("the Pod %s/%s is %s", namespace, name, podState(pod))
		}
		found = pod
		return nil
	})
	return found, err
}

// podState says why a Pod is not where it should be.
func podState(pod *corev1.Pod) string {
	state := []string{string(pod.Status.Phase)}
	for _, s := range pod.Status.ContainerStatuses {
		if w := s.State.Waiting; w != nil {
			state = append(state, strings.TrimSpace(w.Reason+" "+w.Message))
		}
		if t := s.State.Terminated; t != nil {
			state = append(state, strings.TrimSpace(fmt.Sprintf("terminated with %d %s %s", t.ExitCode, t.Reason, t.Message)))
		}
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			state = append(state, c.Message)
		}
	}
	return strings.Join(state, ": ")
}

func waitForServer(ctx context.Context, target Target, opts Options, namespace string) (string, error) {
	pod, err := waitForPod(ctx, target, opts, namespace, serverPodName, func(pod *corev1.Pod) bool {
		return pod.Status.PodIP != "" && slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
		})
	})
	if err != nil {
		return "", err
	}
	return hostPort(pod.Status.PodIP, serverPort), nil
}

// waitForResults waits for the client Pod to end and returns what it reported.
func waitForResults(ctx context.Context, target Target, opts Options, namespace string) (string, error) {
	pod, err := waitForPod(ctx, target, opts, namespace, clientPodName, func(pod *corev1.Pod) bool {
		return pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
	})
	if err != nil {
		return "", err
	}
	if pod.Status.Phase != corev1.PodSucceeded || len(pod.Status.ContainerStatuses) == 0 ||
		pod.Status.ContainerStatuses[0].State.Terminated == nil {
		return "", fmt.Errorf("the client Pod did not finish its probes: %s", podState(pod))
	}
	return pod.Status.ContainerStatuses[0].State.Terminated.Message, nil
}

// probePod satisfies the restricted Pod Security level, which a tenant
// Namespace warns about, and holds no credential of the cluster.
func probePod(name, image string, args ...string) *corev1.Pod {
	no, yes, user := false, true, int64(probeUserID)
	runtimeClass := gvisorRuntimeClass
	quantities := func(cpu, memory string) corev1.ResourceList {
		return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)}
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: corev1.PodSpec{
			RuntimeClassName:             &runtimeClass,
			RestartPolicy:                corev1.RestartPolicyNever,
			AutomountServiceAccountToken: &no,
			EnableServiceLinks:           &no,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: &yes, RunAsUser: &user,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name: "probe", Image: image, Args: args,
				Resources: corev1.ResourceRequirements{Requests: quantities("10m", "32Mi"), Limits: quantities("200m", "64Mi")},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes,
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
		},
	}
}

func serverPod(image string) *corev1.Pod {
	pod := probePod(serverPodName, image, "serve", "--listen", ":"+strconv.Itoa(serverPort))
	// The kubelet's probe is not subject to the policies, so Ready means only
	// that the server listens.
	pod.Spec.Containers[0].ReadinessProbe = &corev1.Probe{
		ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(serverPort)}},
		PeriodSeconds: 2,
	}
	return pod
}

func clientPod(image string, probes []clusterprobe.Probe) (*corev1.Pod, error) {
	encoded, err := clusterprobe.EncodeProbes(probes)
	if err != nil {
		return nil, err
	}
	pod := probePod(clientPodName, image, "check")
	pod.Spec.Containers[0].Env = []corev1.EnvVar{{Name: clusterprobe.EnvProbes, Value: encoded}}
	return pod, nil
}
