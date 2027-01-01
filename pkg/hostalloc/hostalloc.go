// Package hostalloc allocates the slug and default hostname label that
// Applications and Functions share (ADR-0080). Both kinds are reached through
// the same public apps domain, so a slug is unique per Environment across the
// two kinds and a hostname label is unique across the whole cluster.
package hostalloc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/namereserve"
)

const (
	hashLength = 6
	// MaxAttempts bounds the recompute loop; 6 hex digits make even a second
	// collision for the same workload vanishingly unlikely.
	MaxAttempts = 8
)

// Label returns the leftmost label of a workload's default hostname:
// `<slug>-<first 6 hex of SHA-256(workload id)>`. A non-zero attempt appends
// "-<attempt>" to the id first, which is how a collision is resolved.
func Label(slug, workloadID string, attempt int) string {
	seed := workloadID
	if attempt > 0 {
		seed += "-" + strconv.Itoa(attempt)
	}
	sum := sha256.Sum256([]byte(seed))
	return slug + "-" + hex.EncodeToString(sum[:])[:hashLength]
}

// holder is one workload that owns a slug.
type holder struct {
	name string
	slug string
}

// slugHolders lists the Applications and Functions of the namespace.
func slugHolders(ctx context.Context, c client.Client, namespace string) ([]holder, error) {
	var apps paasv1beta1.ApplicationList
	if err := c.List(ctx, &apps, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("hostalloc: list applications: %w", err)
	}
	var fns paasv1beta1.FunctionList
	if err := c.List(ctx, &fns, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("hostalloc: list functions: %w", err)
	}
	out := make([]holder, 0, len(apps.Items)+len(fns.Items))
	for i := range apps.Items {
		a := &apps.Items[i]
		out = append(out, holder{name: a.Name, slug: a.Spec.Name})
	}
	for i := range fns.Items {
		f := &fns.Items[i]
		out = append(out, holder{name: f.Name, slug: f.Spec.Name})
	}
	return out, nil
}

// NameInUse reports whether an Application or a Function of the namespace
// already has slug.
func NameInUse(ctx context.Context, c client.Client, namespace, slug string) (bool, error) {
	holders, err := slugHolders(ctx, c, namespace)
	if err != nil {
		return false, err
	}
	for _, h := range holders {
		if h.slug == slug {
			return true, nil
		}
	}
	return false, nil
}

// PickLabel returns the first candidate label no Application or Function in
// the cluster holds. The check is not atomic with Create; the Orchestrator's
// HostnameConflict detection is the last defence (ADR-0080).
func PickLabel(ctx context.Context, c client.Client, slug, workloadID string) (string, error) {
	for attempt := range MaxAttempts {
		candidate := Label(slug, workloadID, attempt)
		taken, err := labelHeld(ctx, c, candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("hostalloc: no free hostname for slug %q after %d attempts", slug, MaxAttempts)
}

func labelHeld(ctx context.Context, c client.Client, label string) (bool, error) {
	match := client.MatchingLabels{paasv1beta1.LabelHostname: label}
	var apps paasv1beta1.ApplicationList
	if err := c.List(ctx, &apps, match, client.Limit(1)); err != nil {
		return false, fmt.Errorf("hostalloc: check hostname %s: %w", label, err)
	}
	if len(apps.Items) > 0 {
		return true, nil
	}
	var fns paasv1beta1.FunctionList
	if err := c.List(ctx, &fns, match, client.Limit(1)); err != nil {
		return false, fmt.Errorf("hostalloc: check hostname %s: %w", label, err)
	}
	return len(fns.Items) > 0, nil
}

// NameScope is the namereserve scope of workload names. Applications and Functions share it, so
// one reservation keeps a name unique across the two kinds.
const NameScope = "workload"

// WorkloadExists tells namereserve whether the Application or Function a reservation was made
// for has been created. NameInUse is only a cheap early rejection; this is what lets a
// reservation be told apart from one whose creator died (ADR-0130 decision 8).
func WorkloadExists(c client.Client, namespace string) namereserve.HolderExists {
	return func(ctx context.Context, name string) (bool, error) {
		key := client.ObjectKey{Namespace: namespace, Name: name}
		err := c.Get(ctx, key, &paasv1beta1.Application{})
		if err == nil {
			return true, nil
		}
		if !apierrors.IsNotFound(err) {
			return false, fmt.Errorf("hostalloc: get application %s: %w", name, err)
		}
		err = c.Get(ctx, key, &paasv1beta1.Function{})
		if err == nil {
			return true, nil
		}
		if !apierrors.IsNotFound(err) {
			return false, fmt.Errorf("hostalloc: get function %s: %w", name, err)
		}
		return false, nil
	}
}
