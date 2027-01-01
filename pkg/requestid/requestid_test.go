package requestid_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
)

func TestSuffix_IsStableForTheSamePartsAndFormsAValidWorkloadID(t *testing.T) {
	first := requestid.Suffix("trigger-build", "req-1")

	require.Equal(t, first, requestid.Suffix("trigger-build", "req-1"))
	require.True(t, workloadid.Valid(workloadid.Build, "bld-"+first), "suffix %q", first)
}

func TestSuffix_DiffersWhenThePartsOrTheirBoundariesDiffer(t *testing.T) {
	base := requestid.Suffix("a", "bc")

	require.NotEqual(t, base, requestid.Suffix("ab", "c"))
	require.NotEqual(t, base, requestid.Suffix("abc"))
	require.NotEqual(t, base, requestid.Suffix("a", "bd"))
}
