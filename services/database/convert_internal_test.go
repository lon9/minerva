package database

import (
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestDatabaseToProto_FreshDatabaseWithoutPhaseIsProvisioning(t *testing.T) {
	// Arrange: a Database just created, before the operator has written any status.
	db := &paasv1beta1.Database{}

	// Act
	got := databaseToProto(db)

	// Assert
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, got.GetStatus().GetPhase())
}
