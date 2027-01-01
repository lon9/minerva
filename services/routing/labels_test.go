package routing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func TestService_CreateCustomDomain_StoresTheManagedByLabel(t *testing.T) {
	f := newSvc(t)
	in := createInput("www.example.com")
	in.Labels = managedByStackA

	view, err := f.svc.CreateCustomDomain(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, managedByStackA, view.Labels)
}

func TestService_CreateCustomDomain_RejectsAnyOtherLabelKeyBeforeClaimingAnything(t *testing.T) {
	f := newSvc(t)
	in := createInput("www.example.com")
	in.Labels = map[string]string{"team": "x"}

	_, err := f.svc.CreateCustomDomain(context.Background(), in)

	require.ErrorIs(t, err, ErrInvalidArgument)
	require.Empty(t, f.store.rows)
}

func TestService_UpdateCustomDomainLabels_SetsAndClearsTheLabels(t *testing.T) {
	f := newSvc(t)
	created, err := f.svc.CreateCustomDomain(context.Background(), createInput("www.example.com"))
	require.NoError(t, err)

	labeled, err := f.svc.UpdateCustomDomainLabels(context.Background(), svcProject, created.ID, managedByStackA, DomainETag(created.Labels))
	require.NoError(t, err)
	cleared, err := f.svc.UpdateCustomDomainLabels(context.Background(), svcProject, created.ID, nil, DomainETag(labeled.Labels))
	require.NoError(t, err)

	require.Equal(t, managedByStackA, labeled.Labels)
	require.Equal(t, "www.example.com", labeled.Hostname, "only the labels change")
	require.Empty(t, cleared.Labels)
}

func TestService_UpdateCustomDomainLabels_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	f := newSvc(t)
	created, err := f.svc.CreateCustomDomain(context.Background(), createInput("www.example.com"))
	require.NoError(t, err)

	_, err = f.svc.UpdateCustomDomainLabels(context.Background(), svcProject, created.ID, map[string]string{"team": "x"}, DomainETag(created.Labels))

	require.ErrorIs(t, err, ErrInvalidArgument)
	require.Empty(t, f.store.rows[created.ID].Labels)
}

func TestService_UpdateCustomDomainLabels_OfAnotherProjectOrUnknownDomainIsNotFound(t *testing.T) {
	f := newSvc(t)
	created, err := f.svc.CreateCustomDomain(context.Background(), createInput("www.example.com"))
	require.NoError(t, err)

	_, otherProject := f.svc.UpdateCustomDomainLabels(context.Background(), "99999999-9999-9999-9999-999999999999", created.ID, managedByStackA, DomainETag(nil))
	_, unknown := f.svc.UpdateCustomDomainLabels(context.Background(), svcProject, "33333333-3333-3333-3333-333333333399", managedByStackA, DomainETag(nil))

	require.ErrorIs(t, otherProject, ErrDomainNotFound)
	require.ErrorIs(t, unknown, ErrDomainNotFound)
}

func TestService_UpdateCustomDomainLabels_RefusesAMissingOrStaleEtag(t *testing.T) {
	f := newSvc(t)
	created, err := f.svc.CreateCustomDomain(context.Background(), createInput("www.example.com"))
	require.NoError(t, err)

	_, missing := f.svc.UpdateCustomDomainLabels(context.Background(), svcProject, created.ID, managedByStackA, "")
	_, stale := f.svc.UpdateCustomDomainLabels(context.Background(), svcProject, created.ID, nil, DomainETag(managedByStackA))

	require.ErrorIs(t, missing, etag.ErrRequired)
	require.ErrorIs(t, stale, etag.ErrMismatch)
	require.Empty(t, f.store.rows[created.ID].Labels)
}
