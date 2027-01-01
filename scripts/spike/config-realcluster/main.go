// Command config-realcluster checks services/config against a real cluster:
// CreateConfigRevision writes a real immutable K8s Secret plus a ConfigRevision
// CRD, secret values never land in the CRD, the CRD spec is immutable, revision
// numbers are server-assigned, and DeleteConfigRevision removes both.
//
// Prerequisites: a cluster with the paas.dev CRDs applied and the orchestrator
// running (it creates the Namespace from the Environment CRD).
//
//	KUBECONFIG=... go run ./scripts/spike/config-realcluster
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	configsvc "github.com/lon9/minerva/services/config"
)

const (
	projectID     = "11111111-1111-1111-1111-111111111111"
	environmentID = "22222222-2222-2222-2222-222222222222"
	configName    = "app-settings"
)

type staticDirectory struct{}

func (staticDirectory) GetEnvironment(_ context.Context, p, e string) (envensure.Info, error) {
	return envensure.Info{ID: e, ProjectID: p, Name: "spike"}, nil
}

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatalf("FAIL: %v", err)
	}
	fmt.Println("OK: config service and garbage collector verified against the real cluster")
}

// staticSecrets stands in for the Secret Service: this program checks what reaches the cluster.
type staticSecrets struct{}

func (staticSecrets) AccessSecretVersion(context.Context, string, string, string, int32) ([]byte, error) {
	return []byte("s3cret-value"), nil
}

func check(cond bool, format string, args ...any) error {
	if !cond {
		return fmt.Errorf(format, args...)
	}
	fmt.Printf("  ok: "+format+"\n", args...)
	return nil
}

func run(ctx context.Context) error {
	c, err := kubeclient.New()
	if err != nil {
		return err
	}
	svc := configsvc.NewService(c, staticDirectory{}, configsvc.NewK8sSecretStore(c), configsvc.WithSecretAccessor(staticSecrets{}))

	// The Environment CRD is created on the first call; wait for the Namespace.
	var rev *paasv1beta1.ConfigRevision
	deadline := time.Now().Add(60 * time.Second)
	for {
		rev, err = svc.CreateConfigRevision(ctx, configsvc.CreateInput{
			ProjectID: projectID, EnvironmentID: environmentID, ConfigName: configName,
			Data: map[string]string{"LOG_LEVEL": "info"}, SecretRefs: []paasv1beta1.SecretRef{{Name: "DB_PASSWORD", Secret: "db-password", Version: 1}},
		})
		var notReady *envensure.NamespaceNotReadyError
		if errors.As(err, &notReady) && time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			continue
		}
		break
	}
	if err != nil {
		return fmt.Errorf("create revision 1: %w", err)
	}
	ns := paasv1beta1.NamespaceName(environmentID)
	if err := check(rev.Spec.Revision == 1, "first revision is 1 (got %d)", rev.Spec.Revision); err != nil {
		return err
	}

	var secret corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: rev.Spec.SecretName}, &secret); err != nil {
		return fmt.Errorf("get secret: %w", err)
	}
	if err := check(secret.Immutable != nil && *secret.Immutable, "Secret %s is immutable", secret.Name); err != nil {
		return err
	}
	if err := check(string(secret.Data["DB_PASSWORD"]) == "s3cret-value", "Secret holds the value"); err != nil {
		return err
	}

	var stored paasv1beta1.ConfigRevision
	if err := c.Get(ctx, client.ObjectKeyFromObject(rev), &stored); err != nil {
		return err
	}
	if err := check(stored.Spec.Data["LOG_LEVEL"] == "info" && len(stored.Spec.SecretRefs) == 1 && stored.Spec.SecretRefs[0].Name == "DB_PASSWORD",
		"CRD stores data and secret references only: %+v", stored.Spec); err != nil {
		return err
	}
	for _, v := range stored.Spec.Data {
		if v == "s3cret-value" {
			return errors.New("secret value leaked into the CRD data")
		}
	}

	// Spec immutability on a real apiserver.
	stored.Spec.Data["LOG_LEVEL"] = "debug"
	if err := c.Update(ctx, &stored); err == nil {
		return errors.New("CRD spec update was accepted")
	} else if err := check(true, "CRD spec update rejected: %v", err); err != nil {
		return err
	}

	// Revision numbering and the second revision.
	rev2, err := svc.CreateConfigRevision(ctx, configsvc.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ConfigName: configName,
		Data: map[string]string{"LOG_LEVEL": "debug"},
	})
	if err != nil {
		return fmt.Errorf("create revision 2: %w", err)
	}
	if err := check(rev2.Spec.Revision == 2 && rev2.Spec.SecretName == "", "second revision is 2 without a secret"); err != nil {
		return err
	}

	// Another project cannot see the revision.
	if _, err := svc.GetConfigRevision(ctx, "99999999-9999-9999-9999-999999999999", environmentID, rev.Name); err == nil {
		return errors.New("foreign project could read the revision")
	}
	fmt.Println("  ok: foreign project cannot read the revision")

	// Delete removes both the CRD and the Secret.
	if _, err := svc.DeleteConfigRevision(ctx, projectID, environmentID, rev.Name); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	err = c.Get(ctx, types.NamespacedName{Namespace: ns, Name: rev.Spec.SecretName}, &secret)
	if err := check(err != nil, "Secret removed after delete"); err != nil {
		return err
	}
	if _, err := svc.DeleteConfigRevision(ctx, projectID, environmentID, rev2.Name); err != nil {
		return fmt.Errorf("delete 2: %w", err)
	}
	return runGC(ctx, c, svc)
}

// runGC creates four revisions of one config with secrets, pins revision 1 with
// a Release, leaves an orphan Secret behind, and sweeps with keep=2.
func runGC(ctx context.Context, c client.Client, svc *configsvc.Service) error {
	ns := paasv1beta1.NamespaceName(environmentID)
	var revs []*paasv1beta1.ConfigRevision
	for i := 0; i < 4; i++ {
		rev, err := svc.CreateConfigRevision(ctx, configsvc.CreateInput{
			ProjectID: projectID, EnvironmentID: environmentID, ConfigName: "gc-demo",
			Data: map[string]string{"N": fmt.Sprint(i)}, SecretRefs: []paasv1beta1.SecretRef{{Name: "K", Secret: "k", Version: 1}},
		})
		if err != nil {
			return fmt.Errorf("gc: create revision: %w", err)
		}
		revs = append(revs, rev)
	}
	pin := &paasv1beta1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "gc-pin", Namespace: ns},
		Spec: paasv1beta1.ReleaseSpec{
			ApplicationRef: "app", BuildRef: "b", ConfigRef: revs[0].Name,
			Container:       paasv1beta1.ContainerSpec{Port: 8080},
			RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
		},
	}
	if err := c.Create(ctx, pin); err != nil {
		return fmt.Errorf("gc: create pinning release: %w", err)
	}
	// An orphan Secret: written, but its ConfigRevision never was.
	store := configsvc.NewK8sSecretStore(c)
	orphan := configsvc.SecretRef{Namespace: ns, Name: "cfg-gc-demo-99"}
	if err := store.Put(ctx, orphan, map[string]string{"K": "v"}); err != nil {
		return fmt.Errorf("gc: put orphan: %w", err)
	}
	time.Sleep(2 * time.Second)

	res, err := configsvc.NewGarbageCollector(c, store, configsvc.GCOptions{KeepPerConfig: 2, OrphanGrace: time.Second}).Collect(ctx)
	if err != nil {
		return fmt.Errorf("gc: collect: %w", err)
	}
	exists := func(name string) bool {
		return c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, &paasv1beta1.ConfigRevision{}) == nil
	}
	if err := check(exists(revs[0].Name), "pinned revision 1 survived"); err != nil {
		return err
	}
	if err := check(!exists(revs[1].Name), "unpinned revision 2 outside the newest 2 was deleted"); err != nil {
		return err
	}
	if err := check(exists(revs[2].Name) && exists(revs[3].Name), "newest 2 revisions kept"); err != nil {
		return err
	}
	if err := check(len(res.DeletedOrphanSecrets) == 1 && res.DeletedOrphanSecrets[0] == orphan, "orphan Secret collected: %+v", res); err != nil {
		return err
	}
	// Clean up what this stage created.
	if err := c.Delete(ctx, pin); err != nil {
		return err
	}
	_, err = configsvc.NewGarbageCollector(c, store, configsvc.GCOptions{KeepPerConfig: 1, OrphanGrace: time.Second}).Collect(ctx)
	return err
}
