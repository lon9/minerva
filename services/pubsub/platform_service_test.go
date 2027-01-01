package pubsub_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/pubsub"
)

func newPlatformService(f *serviceFixture) *pubsub.PlatformService {
	return pubsub.NewPlatformService(f.accounts)
}

func TestPlatformService_SuspendRequiresAReasonAndAKnownProject(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	p := newPlatformService(f)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")

	// Act
	_, noReason := p.SuspendAccount(context.Background(), project, "  ")
	_, badID := p.SuspendAccount(context.Background(), "not-a-uuid", "abuse")
	_, unknown := p.SuspendAccount(context.Background(), uuid.New().String(), "abuse")

	// Assert
	require.ErrorIs(t, noReason, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, badID, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, unknown, pubsub.ErrNotFound)
}

func TestPlatformService_SuspendThenResumeRoundTrips(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	p := newPlatformService(f)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")

	// Act
	suspended, err := p.SuspendAccount(context.Background(), project, " abuse ")
	require.NoError(t, err)
	resumed, err := p.ResumeAccount(context.Background(), project)
	require.NoError(t, err)

	// Assert
	require.NotNil(t, suspended.SuspendedAt)
	require.Equal(t, "abuse", suspended.SuspendReason)
	require.Nil(t, resumed.SuspendedAt)
}

func TestPlatformService_ListAllAccountsRejectsMalformedIDs(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	p := newPlatformService(f)

	_, _, badProject := p.ListAllAccounts(context.Background(), pubsub.PlatformListInput{ProjectID: "x"})
	_, _, badToken := p.ListAllAccounts(context.Background(), pubsub.PlatformListInput{PageToken: "x"})

	require.ErrorIs(t, badProject, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, badToken, pubsub.ErrInvalidArgument)
}
