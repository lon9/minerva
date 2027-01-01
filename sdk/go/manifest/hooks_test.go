package manifest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApply_Hooks(t *testing.T) {
	ctx := context.Background()

	t.Run("ConfirmPlan sees the plan apply built and can stop it before any write", func(t *testing.T) {
		// Arrange
		c := newCluster(nil)
		refused := errors.New("changed since the plan")
		var seen int
		opts := fastOpts
		opts.ConfirmPlan = func(p Plan) error {
			seen = len(p.Entries)
			return refused
		}

		// Act
		res, err := Apply(ctx, c, c, topicAndSub(), opts)

		// Assert
		require.ErrorIs(t, err, refused)
		assert.Equal(t, 2, seen)
		assert.Empty(t, res.Outcomes)
		assert.Empty(t, c.calls)
	})

	t.Run("OnOutcome reports each resource as it finishes", func(t *testing.T) {
		c := newCluster(nil)
		var seen []Status
		opts := fastOpts
		opts.OnOutcome = func(o Outcome) { seen = append(seen, o.Status) }

		res, err := Apply(ctx, c, c, topicAndSub(), opts)

		require.NoError(t, err)
		assert.Equal(t, statuses(res), seen)
		assert.Len(t, seen, 2)
	})

	t.Run("OnOutcome also reports failed and skipped resources", func(t *testing.T) {
		c := newCluster(nil)
		c.denyCreate = "orders"
		var seen []Status
		opts := fastOpts
		opts.OnOutcome = func(o Outcome) { seen = append(seen, o.Status) }

		_, err := Apply(ctx, c, c, topicAndSub(), opts)

		require.Error(t, err)
		assert.Equal(t, []Status{StatusFailed, StatusSkipped}, seen)
	})

	t.Run("BeforeResource stops the run and skips the rest", func(t *testing.T) {
		c := newCluster(nil)
		expiring := errors.New("token is about to expire")
		calls := 0
		opts := fastOpts
		opts.BeforeResource = func(Resolved) error {
			if calls++; calls > 1 {
				return expiring
			}
			return nil
		}

		res, err := Apply(ctx, c, c, topicAndSub(), opts)

		require.ErrorIs(t, err, expiring)
		assert.Equal(t, []Status{StatusCreated, StatusSkipped}, statuses(res))
		assert.Equal(t, []string{"create Topic/orders"}, c.calls)
	})
}
