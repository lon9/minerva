package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/resname"
)

// ErrApplicationUnusable means a workspace cannot be opened to an Application (ADR-0174): it is
// not in the Environment, is not AVAILABLE, or does not declare the port.
var ErrApplicationUnusable = errors.New("workspace: the application cannot be reached from a workspace")

const (
	// maxAccessApplications and maxAccessPorts match the CRD.
	maxAccessApplications = 4
	maxAccessPorts        = 4
	maxPort               = 65535
)

// ApplicationAccessInput asks to open TCP ports of one Application to a workspace.
type ApplicationAccessInput struct {
	// Application is the Application's name in the Environment.
	Application string
	Ports       []int32
}

// validateAccessRequest checks the shape of the application_access part of a create, without the
// cluster.
func validateAccessRequest(in []ApplicationAccessInput) error {
	if len(in) > maxAccessApplications {
		return invalidArgument("application_access: at most %d applications may be named", maxAccessApplications)
	}
	seen := map[string]bool{}
	for _, a := range in {
		if err := resname.Validate(a.Application); err != nil {
			return invalidArgument("application_access: application: %v", err)
		}
		if seen[a.Application] {
			return invalidArgument("application_access: application %s is listed twice", a.Application)
		}
		seen[a.Application] = true
		if len(a.Ports) == 0 || len(a.Ports) > maxAccessPorts {
			return invalidArgument("application_access: %s needs 1 to %d ports", a.Application, maxAccessPorts)
		}
		ports := map[int32]bool{}
		for _, p := range a.Ports {
			if p < 1 || p > maxPort {
				return invalidArgument("application_access: port %d of %s must be between 1 and %d", p, a.Application, maxPort)
			}
			if ports[p] {
				return invalidArgument("application_access: port %d of %s is listed twice", p, a.Application)
			}
			ports[p] = true
		}
	}
	return nil
}

// resolveApplicationAccess turns the names into CRD entries after checking that each Application
// is in the Environment's Namespace, is Ready and declares every port as the container.port of its
// active Release (a web Application's one port, or a worker's internal TCP port: ADR-0177).
func (s *Service) resolveApplicationAccess(ctx context.Context, namespace, projectID string, in []ApplicationAccessInput) ([]paasv1beta1.WorkspaceApplicationAccess, error) {
	var out []paasv1beta1.WorkspaceApplicationAccess
	for _, a := range in {
		app, err := s.findApplication(ctx, namespace, projectID, a.Application)
		if err != nil {
			return nil, err
		}
		port, err := s.activePort(ctx, app)
		if err != nil {
			return nil, err
		}
		for _, p := range a.Ports {
			if p != port {
				return nil, fmt.Errorf("%w: %s does not declare port %d (its port is %d)", ErrApplicationUnusable, a.Application, p, port)
			}
		}
		ports := slices.Clone(a.Ports)
		slices.Sort(ports)
		out = append(out, paasv1beta1.WorkspaceApplicationAccess{ApplicationRef: app.Name, Name: a.Application, Ports: ports})
	}
	return out, nil
}

func (s *Service) findApplication(ctx context.Context, namespace, projectID, name string) (*paasv1beta1.Application, error) {
	var list paasv1beta1.ApplicationList
	if err := s.client.List(ctx, &list, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: name}); err != nil {
		return nil, fmt.Errorf("workspace: list applications: %w", err)
	}
	for i := range list.Items {
		app := &list.Items[i]
		if app.Labels[paasv1beta1.LabelProjectID] != projectID || !app.DeletionTimestamp.IsZero() {
			continue
		}
		if !meta.IsStatusConditionTrue(app.Status.Conditions, paasv1beta1.ConditionReady) {
			return nil, fmt.Errorf("%w: application %s is not AVAILABLE", ErrApplicationUnusable, name)
		}
		return app, nil
	}
	return nil, fmt.Errorf("%w: application %s is not in this Environment", ErrApplicationUnusable, name)
}

// activePort is the port the Application's active Release declares.
func (s *Service) activePort(ctx context.Context, app *paasv1beta1.Application) (int32, error) {
	if app.Spec.ActiveReleaseRef == "" {
		return 0, fmt.Errorf("%w: application %s has no active release", ErrApplicationUnusable, app.Spec.Name)
	}
	var rel paasv1beta1.Release
	err := s.client.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Spec.ActiveReleaseRef}, &rel)
	if apierrors.IsNotFound(err) {
		return 0, fmt.Errorf("%w: application %s has no active release", ErrApplicationUnusable, app.Spec.Name)
	}
	if err != nil {
		return 0, fmt.Errorf("workspace: get release %s: %w", app.Spec.ActiveReleaseRef, err)
	}
	if rel.Spec.Container.Port == 0 {
		return 0, fmt.Errorf("%w: application %s declares no port (a worker needs container.port)", ErrApplicationUnusable, app.Spec.Name)
	}
	return rel.Spec.Container.Port, nil
}
