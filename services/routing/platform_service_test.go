package routing

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routingrepo"
)

// memPlatformStore adapts memStore to PlatformStore.
type memPlatformStore struct{ *memStore }

func (m memPlatformStore) GetByID(_ context.Context, id string) (routingrepo.CustomDomain, error) {
	d, ok := m.rows[id]
	if !ok {
		return routingrepo.CustomDomain{}, routingrepo.ErrNotFound
	}
	return d, nil
}

func (m memPlatformStore) ListAll(_ context.Context, f routingrepo.AllFilter, _ int, _ string) ([]routingrepo.CustomDomain, string, error) {
	var out []routingrepo.CustomDomain
	for _, id := range m.order {
		d := m.rows[id]
		if (f.Hostname == "" || d.Hostname == f.Hostname) && (f.ProjectID == "" || d.ProjectID == f.ProjectID) && (f.State == "" || d.State == f.State) {
			out = append(out, d)
		}
	}
	return out, "", nil
}

type memBlocks struct {
	entries map[string]routingrepo.BlockedHostname
}

func (m *memBlocks) Block(_ context.Context, hostname, reason string) (routingrepo.BlockedHostname, error) {
	if m.entries == nil {
		m.entries = map[string]routingrepo.BlockedHostname{}
	}
	if existing, ok := m.entries[hostname]; ok {
		return existing, nil
	}
	b := routingrepo.BlockedHostname{Hostname: hostname, Reason: reason, CreatedAt: svcNow}
	m.entries[hostname] = b
	return b, nil
}

func (m *memBlocks) Unblock(_ context.Context, hostname string) error {
	delete(m.entries, hostname)
	return nil
}

func (m *memBlocks) IsBlocked(_ context.Context, hostname string) (bool, error) {
	_, ok := m.entries[hostname]
	return ok, nil
}

func (m *memBlocks) List(_ context.Context, _ int, _ string) ([]routingrepo.BlockedHostname, string, error) {
	var out []routingrepo.BlockedHostname
	for _, b := range m.entries {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hostname < out[j].Hostname })
	return out, "", nil
}

func newPlatform(t *testing.T) (*PlatformService, *svcFixture, *memBlocks) {
	t.Helper()
	f := newSvc(t)
	blocks := &memBlocks{}
	f.svc.Blocklist = blocks
	return &PlatformService{
		Store: memPlatformStore{f.store}, Blocks: blocks, Realizer: f.realizer,
		Policy: f.svc.Policy, Views: f.svc, Now: func() time.Time { return svcNow },
	}, f, blocks
}

func TestPlatform_ListAll_SearchesAcrossProjects(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()
	a, err := f.svc.CreateCustomDomain(ctx, createInput("a.example.com"))
	require.NoError(t, err)
	other := createInput("b.example.com")
	other.ProjectID = "99999999-9999-9999-9999-999999999999"
	b, err := f.svc.CreateCustomDomain(ctx, other)
	require.NoError(t, err)

	// Act
	all, _, err := p.ListAllCustomDomains(ctx, PlatformListInput{})
	require.NoError(t, err)
	byHost, _, err := p.ListAllCustomDomains(ctx, PlatformListInput{Hostname: " B.Example.com. "})
	require.NoError(t, err)

	// Assert
	require.Len(t, all, 2)
	require.Equal(t, a.ID, all[0].ID)
	require.Len(t, byHost, 1)
	require.Equal(t, b.ID, byHost[0].ID, "the hostname filter is normalized like a claim")
}

func TestPlatform_ListAll_RejectsAMalformedProjectID(t *testing.T) {
	// Arrange
	p, _, _ := newPlatform(t)

	// Act
	_, _, err := p.ListAllCustomDomains(context.Background(), PlatformListInput{ProjectID: "nope"})

	// Assert
	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestPlatform_ForceRelease_RemovesTheCRDAndRecordsTheReason(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()
	d, err := f.svc.CreateCustomDomain(ctx, createInput("a.example.com"))
	require.NoError(t, err)
	require.NoError(t, f.store.SetState(ctx, d.ID, string(StateActive), "", nil))

	// Act
	view, err := p.ForceReleaseCustomDomain(ctx, d.ID, "phishing report #42")

	// Assert
	require.NoError(t, err)
	require.Equal(t, StateReleased, view.State)
	require.Equal(t, "phishing report #42", f.store.rows[d.ID].FailureReason)
	require.Equal(t, []string{d.ID}, f.realizer.unrealized)
}

func TestPlatform_ForceRelease_SkipsTheClusterForAClaimThatWasNeverServed(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()
	d, err := f.svc.CreateCustomDomain(ctx, createInput("a.example.com"))
	require.NoError(t, err)

	// Act
	view, err := p.ForceReleaseCustomDomain(ctx, d.ID, "abuse")

	// Assert
	require.NoError(t, err)
	require.Equal(t, StateReleased, view.State)
	require.Empty(t, f.realizer.unrealized)
}

func TestPlatform_ForceRelease_IsIdempotentForAReleasedDomain(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()
	d, err := f.svc.CreateCustomDomain(ctx, createInput("a.example.com"))
	require.NoError(t, err)
	_, err = p.ForceReleaseCustomDomain(ctx, d.ID, "abuse")
	require.NoError(t, err)

	// Act
	view, err := p.ForceReleaseCustomDomain(ctx, d.ID, "again")

	// Assert
	require.NoError(t, err)
	require.Equal(t, StateReleased, view.State)
	require.Equal(t, "abuse", f.store.rows[d.ID].FailureReason, "the first reason is kept")
}

func TestPlatform_ForceRelease_RequiresAReasonAndAKnownDomain(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()
	d, err := f.svc.CreateCustomDomain(ctx, createInput("a.example.com"))
	require.NoError(t, err)

	// Act
	_, noReason := p.ForceReleaseCustomDomain(ctx, d.ID, "  ")
	_, unknown := p.ForceReleaseCustomDomain(ctx, "44444444-4444-4444-4444-444444444444", "abuse")

	// Assert
	require.ErrorIs(t, noReason, ErrInvalidArgument)
	require.ErrorIs(t, unknown, ErrDomainNotFound)
	require.Equal(t, string(StatePendingDNS), f.store.rows[d.ID].State, "nothing changed")
}

func TestPlatform_BlockHostname_RejectsNewClaimsOnThatName(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()

	// Act
	blocked, err := p.BlockHostname(ctx, " Evil.Example.com ", "phishing")
	_, createErr := f.svc.CreateCustomDomain(ctx, createInput("evil.example.com"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "evil.example.com", blocked.Hostname)
	require.ErrorIs(t, createErr, ErrHostnameBlocked)
}

func TestPlatform_BlockHostname_RequiresAReasonAndAValidHostname(t *testing.T) {
	// Arrange
	p, _, blocks := newPlatform(t)
	ctx := context.Background()

	// Act
	_, noReason := p.BlockHostname(ctx, "evil.example.com", "")
	_, badName := p.BlockHostname(ctx, "*.example.com", "phishing")

	// Assert
	require.ErrorIs(t, noReason, ErrInvalidArgument)
	require.ErrorIs(t, badName, ErrInvalidHostname)
	require.Empty(t, blocks.entries)
}

func TestPlatform_UnblockHostname_AllowsClaimsAgain(t *testing.T) {
	// Arrange
	p, f, _ := newPlatform(t)
	ctx := context.Background()
	_, err := p.BlockHostname(ctx, "evil.example.com", "phishing")
	require.NoError(t, err)

	// Act
	require.NoError(t, p.UnblockHostname(ctx, "evil.example.com"))
	_, createErr := f.svc.CreateCustomDomain(ctx, createInput("evil.example.com"))

	// Assert
	require.NoError(t, createErr)
}

func TestPlatform_ListBlockedHostnames_ReturnsEntries(t *testing.T) {
	// Arrange
	p, _, _ := newPlatform(t)
	ctx := context.Background()
	_, err := p.BlockHostname(ctx, "b.example.com", "x")
	require.NoError(t, err)
	_, err = p.BlockHostname(ctx, "a.example.com", "y")
	require.NoError(t, err)

	// Act
	entries, _, err := p.ListBlockedHostnames(ctx, 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, entries, 2)
	require.Equal(t, "a.example.com", entries[0].Hostname)
}
