package keyedlimit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLimiter_capsPerKeyAndFreesASlotOnceOnRelease(t *testing.T) {
	// Arrange
	l := New(2)
	releaseA, okA := l.Acquire("p1")
	_, okB := l.Acquire("p1")

	// Act
	_, okOver := l.Acquire("p1")
	_, okOther := l.Acquire("p2")
	releaseA()
	releaseA() // a second release must not free a second slot
	_, okAfterRelease := l.Acquire("p1")
	_, okStillFull := l.Acquire("p1")

	// Assert
	require.True(t, okA)
	require.True(t, okB)
	require.False(t, okOver)
	require.True(t, okOther, "another project has its own cap")
	require.True(t, okAfterRelease)
	require.False(t, okStillFull)
}

func TestLimiter_forgetsAKeyOnceItsLastStreamEnds(t *testing.T) {
	// Arrange
	l := New(1)
	release, _ := l.Acquire("p1")

	// Act
	release()

	// Assert
	require.Empty(t, l.active)
}
