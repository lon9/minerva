package managedlabel_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/managedlabel"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestValidate_AcceptsNilEmptyAndTheReservedKey(t *testing.T) {
	require.NoError(t, managedlabel.Validate(nil))
	require.NoError(t, managedlabel.Validate(map[string]string{}))
	require.NoError(t, managedlabel.Validate(map[string]string{managedlabel.Key: "project-prod"}))
	require.NoError(t, managedlabel.Validate(map[string]string{managedlabel.Key: "a.b_c-d"}))
}

func TestValidate_RejectsAnyOtherKey(t *testing.T) {
	err := managedlabel.Validate(map[string]string{"team": "x"})

	require.ErrorIs(t, err, managedlabel.ErrInvalid)
}

func TestValidate_RejectsAnOtherKeyBesideTheReservedOne(t *testing.T) {
	err := managedlabel.Validate(map[string]string{managedlabel.Key: "m", "team": "x"})

	require.ErrorIs(t, err, managedlabel.ErrInvalid)
}

func TestValidate_RejectsAnEmptyOrMalformedValue(t *testing.T) {
	for name, v := range map[string]string{
		"empty":        "",
		"leading dash": "-a",
		"space":        "a b",
		"slash":        "a/b",
		"too long":     strings.Repeat("a", managedlabel.MaxValueLength+1),
	} {
		t.Run(name, func(t *testing.T) {
			err := managedlabel.Validate(map[string]string{managedlabel.Key: v})

			require.ErrorIs(t, err, managedlabel.ErrInvalid)
		})
	}
}

func TestValidate_AcceptsAValueOfTheMaximumLength(t *testing.T) {
	err := managedlabel.Validate(map[string]string{managedlabel.Key: strings.Repeat("a", managedlabel.MaxValueLength)})

	require.NoError(t, err)
}

func TestManager_ReturnsTheValueOrEmpty(t *testing.T) {
	require.Equal(t, "m", managedlabel.Manager(map[string]string{managedlabel.Key: "m"}))
	require.Equal(t, "", managedlabel.Manager(nil))
	require.Equal(t, "", managedlabel.Manager(map[string]string{"x": "y"}))
}

func TestOrEmpty_TurnsNilIntoAnEmptyMapAndKeepsOthers(t *testing.T) {
	require.NotNil(t, managedlabel.OrEmpty(nil))
	require.Empty(t, managedlabel.OrEmpty(nil))
	in := map[string]string{managedlabel.Key: "m"}
	require.Equal(t, in, managedlabel.OrEmpty(in))
}

func TestExtract_ReturnsOnlyTheReservedKeyOfAnObjectsLabels(t *testing.T) {
	object := map[string]string{"paas.dev/project-id": "p", managedlabel.Key: "m", "other": "x"}

	got := managedlabel.Extract(object)

	require.Equal(t, map[string]string{managedlabel.Key: "m"}, got)
}

func TestExtract_ReturnsAnEmptyMapWhenTheObjectIsNotManaged(t *testing.T) {
	require.Empty(t, managedlabel.Extract(nil))
	require.Empty(t, managedlabel.Extract(map[string]string{"paas.dev/project-id": "p"}))
}

func TestMerge_SetsTheReservedKeyAndKeepsTheOtherObjectLabels(t *testing.T) {
	object := map[string]string{"paas.dev/project-id": "p"}

	got := managedlabel.Merge(object, map[string]string{managedlabel.Key: "m"})

	require.Equal(t, map[string]string{"paas.dev/project-id": "p", managedlabel.Key: "m"}, got)
	require.Equal(t, map[string]string{"paas.dev/project-id": "p"}, object, "the input is not mutated")
}

func TestMerge_ReplacesAnExistingManagerAndRemovesItWhenLabelsAreEmpty(t *testing.T) {
	object := map[string]string{"paas.dev/project-id": "p", managedlabel.Key: "old"}

	replaced := managedlabel.Merge(object, map[string]string{managedlabel.Key: "new"})
	cleared := managedlabel.Merge(object, nil)

	require.Equal(t, "new", replaced[managedlabel.Key])
	require.Equal(t, map[string]string{"paas.dev/project-id": "p"}, cleared)
	require.Equal(t, "old", object[managedlabel.Key], "the input is not mutated")
}

func TestMerge_OfANilObjectLabelsMapReturnsAUsableMap(t *testing.T) {
	got := managedlabel.Merge(nil, map[string]string{managedlabel.Key: "m"})

	require.Equal(t, map[string]string{managedlabel.Key: "m"}, got)
}

func TestRequireLabelsOnlyMask_AcceptsAMaskNamingOnlyLabels(t *testing.T) {
	err := managedlabel.RequireLabelsOnlyMask(&projectv1.Environment{}, &fieldmaskpb.FieldMask{Paths: []string{"labels"}})

	require.NoError(t, err)
}

func TestRequireLabelsOnlyMask_RejectsAnyOtherMask(t *testing.T) {
	for name, paths := range map[string][]string{
		"empty":        nil,
		"another path": {"name"},
		"with labels":  {"labels", "name"},
		"unknown path": {"nope"},
		"wildcard":     {"*"},
	} {
		t.Run(name, func(t *testing.T) {
			err := managedlabel.RequireLabelsOnlyMask(&projectv1.Environment{}, &fieldmaskpb.FieldMask{Paths: paths})

			require.ErrorIs(t, err, managedlabel.ErrInvalidMask)
		})
	}
}
