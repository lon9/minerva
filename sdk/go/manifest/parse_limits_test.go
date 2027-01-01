package manifest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_RefusesAliasExpansion(t *testing.T) {
	t.Run("a large value repeated through aliases", func(t *testing.T) {
		doc := "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: t\nspec:\n  a: &a \"" +
			strings.Repeat("x", 100_000) + "\"\n  b: [" + strings.Repeat("*a,", 200) + "*a]\n"
		_, err := Parse(strings.NewReader(doc))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "too large once its aliases are expanded")
	})

	t.Run("the budget is shared by all documents", func(t *testing.T) {
		doc := "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: t\nspec:\n  a: &a \"" +
			strings.Repeat("x", 100_000) + "\"\n  b: [" + strings.Repeat("*a,", 30) + "*a]\n"
		_, err := Parse(strings.NewReader(strings.Repeat(doc+"---\n", 5)))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "too large once its aliases are expanded")
	})

	t.Run("an alias that contains itself", func(t *testing.T) {
		_, err := Parse(strings.NewReader("a: &a\n  b: *a\n"))
		require.Error(t, err)
	})

	t.Run("an ordinary alias still works", func(t *testing.T) {
		doc := "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: &m\n  name: t\nspec: {}\n"
		rs, err := Parse(strings.NewReader(doc))
		require.NoError(t, err)
		assert.Len(t, rs, 1)
	})
}

func TestApplyEnvironment(t *testing.T) {
	cfg := func(env string) Resource {
		return Resource{Kind: KindConfig, Metadata: Metadata{Name: "c", Environment: env}, Document: 1}
	}

	t.Run("overrides environment-scoped resources only", func(t *testing.T) {
		out, err := ApplyEnvironment([]Resource{cfg("staging"), {Kind: KindTopic, Metadata: Metadata{Name: "t"}}}, "prod")
		require.NoError(t, err)
		assert.Equal(t, "prod", out[0].Metadata.Environment)
		assert.Empty(t, out[1].Metadata.Environment)
	})

	t.Run("does not change its input", func(t *testing.T) {
		in := []Resource{cfg("staging")}
		_, err := ApplyEnvironment(in, "prod")
		require.NoError(t, err)
		assert.Equal(t, "staging", in[0].Metadata.Environment)
	})

	t.Run("refuses resources the override makes identical", func(t *testing.T) {
		_, err := ApplyEnvironment([]Resource{cfg("staging"), cfg("prod")}, "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate")
	})

	t.Run("does nothing without an override", func(t *testing.T) {
		out, err := ApplyEnvironment([]Resource{cfg("staging"), cfg("prod")}, "")
		require.NoError(t, err)
		assert.Equal(t, "staging", out[0].Metadata.Environment)
	})
}

// A YAML decoder reports every pair of duplicate keys, so the first one has to
// stop the parse: a few KB would otherwise allocate gigabytes.
func TestParse_RefusesADuplicateKeyOnce(t *testing.T) {
	doc := "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: t\nspec:\n" + strings.Repeat("  a: 1\n", 500)

	_, err := Parse(strings.NewReader(doc))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `line 7: key "a" is written twice`)
	assert.Less(t, len(err.Error()), 200)
}

// The decoder calls keys duplicates by node kind and value alone, so these all
// are, however different they look.
func TestParse_RefusesKeysTheDecoderWouldCallDuplicates(t *testing.T) {
	head := "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata:\n  name: &k t\nspec:\n"
	var tagged strings.Builder
	for i := range 500 {
		fmt.Fprintf(&tagged, "  !a%d k: 1\n", i)
	}
	for name, body := range map[string]string{
		"sequence keys": strings.Repeat("  ? []\n  : 1\n", 500),
		"tagged keys":   tagged.String(),
		"alias keys":    strings.Repeat("  *k : 1\n", 500),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(head + body))

			require.Error(t, err)
			assert.Less(t, len(err.Error()), 200)
		})
	}
}
