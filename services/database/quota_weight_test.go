package database_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/database"
)

func TestQuotaUnits_WeighAPlanByItsMemoryAndHAByItsInstances(t *testing.T) {
	cases := []struct {
		name string
		plan paasv1beta1.DatabasePlan
		ha   bool
		want int
	}{
		{"nano is the unit", paasv1beta1.DatabasePlanNano, false, 1},
		{"small is four nanos of memory", paasv1beta1.DatabasePlanSmall, false, 4},
		{"medium is sixteen nanos of memory", paasv1beta1.DatabasePlanMedium, false, 16},
		{"HA runs three instances", paasv1beta1.DatabasePlanSmall, true, 12},
		{"HA nano", paasv1beta1.DatabasePlanNano, true, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := database.QuotaUnits(paasv1beta1.DatabaseSpec{Plan: tc.plan, HighAvailability: tc.ha})

			// Assert
			require.Equal(t, tc.want, got)
		})
	}
}

func TestCreateDatabase_ReservesTheUnitsOfThePlanAndInstances(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	in := validCreate()
	in.Plan = paasv1beta1.DatabasePlanMedium
	in.StorageGB = 100
	in.HighAvailability = true
	svc := newService(t, newClient(t, readyEnvironment(testProject)), database.WithQuota(quota))

	// Act
	_, err := svc.CreateDatabase(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{48}, quota.deltas)
}

func TestDeleteDatabase_ReturnsTheWeightOfTheDeletedDatabase(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.DeletionProtection = false
		d.Spec.HighAvailability = true
	}))
	quota := &fakeQuota{}

	// Act
	err := newService(t, c, database.WithQuota(quota)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{-12}, quota.deltas)
}

func TestUpdateDatabase_ReservesOnlyTheGrowthInWeight(t *testing.T) {
	// Arrange: db.small (4) to db.small with HA (12).
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	quota := &fakeQuota{}

	// Act
	_, err := updateDatabase(t, newService(t, c, database.WithQuota(quota)), context.Background(), update(dbID(1), func(in *change) {
		in.HighAvailability = new(true)
	}))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{8}, quota.deltas)
}

func TestUpdateDatabase_ReturnsTheShrinkInWeightAfterTheWrite(t *testing.T) {
	// Arrange: db.small (4) down to db.nano (1); 8 GB fits nano.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) { d.Spec.StorageGB = 8 }))
	quota := &fakeQuota{}

	// Act
	_, err := updateDatabase(t, newService(t, c, database.WithQuota(quota)), context.Background(), update(dbID(1), func(in *change) {
		in.Plan = new(paasv1beta1.DatabasePlanNano)
	}))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []int{-3}, quota.deltas)
}

func TestUpdateDatabase_RefusesGrowthTheClusterHasNoRoomFor(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	quota := &fakeQuota{reserveErr: database.ErrQuotaExceeded}

	// Act
	_, err := updateDatabase(t, newService(t, c, database.WithQuota(quota)), context.Background(), update(dbID(1), func(in *change) {
		in.HighAvailability = new(true)
	}))

	// Assert
	require.ErrorIs(t, err, database.ErrQuotaExceeded)
	require.False(t, getDatabase(t, c, dbID(1)).Spec.HighAvailability)
}

func TestUpdateDatabase_ReservesNothingWhenTheWeightIsUnchanged(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	quota := &fakeQuota{}

	// Act
	_, err := updateDatabase(t, newService(t, c, database.WithQuota(quota)), context.Background(), update(dbID(1), func(in *change) {
		in.DisplayName = new("renamed")
	}))

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.deltas)
}
