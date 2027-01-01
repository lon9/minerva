package template_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	engine "github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/manifest/template"
)

const limit = 1 << 16

func str(name string) template.Parameter {
	return template.Parameter{Name: name, Type: template.String}
}

func app(display string) string {
	return "apiVersion: minerva.dev/v1\nkind: Application\nmetadata: {name: web}\nspec:\n  kind: APPLICATION_KIND_WEB\n  displayName: " + display + "\n"
}

func expand(t *testing.T, manifest string, params []template.Parameter, values map[string]string) []engine.Resource {
	t.Helper()
	out, err := template.Expand(manifest, params, values, limit)
	require.NoError(t, err)
	rs, err := engine.Parse(strings.NewReader(out))
	require.NoError(t, err, out)
	return rs
}

func displayName(rs []engine.Resource) string {
	return rs[0].Spec.(*applicationv1.CreateApplicationRequest).GetDisplayName()
}

func TestExpand_InsertsValuesAsStrings(t *testing.T) {
	for _, value := range []string{"plain", "true", "123", "null", "a: b", "- x", "{y}", "first\n---\nkind: Topic", "${other}", "$${x}", "*alias", "&a"} {
		t.Run(value, func(t *testing.T) {
			rs := expand(t, app("${v}"), []template.Parameter{str("v")}, map[string]string{"v": value})

			require.Len(t, rs, 1)
			assert.Equal(t, value, displayName(rs))
		})
	}
}

func TestExpand_ReplacesPartOfAStringAndEscapes(t *testing.T) {
	rs := expand(t, app(`"${app}-db $${HOME} ${app}"`), []template.Parameter{str("app")}, map[string]string{"app": "shop"})

	assert.Equal(t, "shop-db ${HOME} shop", displayName(rs))
}

func TestExpand_Types(t *testing.T) {
	const m = "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: t}\nspec:\n  maxMsgBytes: ${size}\n"
	size := template.Parameter{Name: "size", Type: template.Integer, Default: proto.String("2048")}

	t.Run("an integer stands for the whole value", func(t *testing.T) {
		rs := expand(t, m, []template.Parameter{size}, nil)
		assert.EqualValues(t, 2048, rs[0].Spec.(*pubsubv1.CreateTopicRequest).GetMaxMsgBytes())
	})

	t.Run("an integer cannot be part of a string", func(t *testing.T) {
		_, err := template.Expand(app("n-${size}"), []template.Parameter{size}, nil, limit)
		assert.ErrorContains(t, err, "whole value")
	})

	t.Run("a value of the wrong type is refused", func(t *testing.T) {
		_, err := template.Expand(m, []template.Parameter{size}, map[string]string{"size": "1; x"}, limit)
		assert.ErrorContains(t, err, "integer")
		b := template.Parameter{Name: "size", Type: template.Boolean}
		_, err = template.Expand(m, []template.Parameter{b}, map[string]string{"size": "yes"}, limit)
		assert.ErrorContains(t, err, "true or false")
	})
}

func TestExpand_Refuses(t *testing.T) {
	cases := []struct {
		name, manifest, want string
		params               []template.Parameter
		values               map[string]string
	}{
		{name: "an undeclared placeholder", manifest: app("${nope}"), want: "nope"},
		{name: "a value for an undeclared parameter", manifest: app("x"), values: map[string]string{"z": "1"}, want: "z"},
		{name: "a parameter with neither value nor default", manifest: app("${v}"), params: []template.Parameter{str("v")}, want: "needs a value"},
		{name: "an unfinished placeholder", manifest: app(`"${v:-x}"`), params: []template.Parameter{str("v")}, values: map[string]string{"v": "1"}, want: "$${"},
		{name: "an alias", manifest: "a: &a x\nb: *a\n", want: "alias"},
		{name: "a project", manifest: "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: t, project: other}\n", want: "metadata.project"},
		{name: "a duplicated parameter", manifest: app("x"), params: []template.Parameter{str("v"), str("v")}, want: "twice"},
		{name: "a bad parameter name", manifest: app("x"), params: []template.Parameter{str("a b")}, want: "name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := template.Expand(c.manifest, c.params, c.values, limit)
			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestExpand_BoundsTheResult(t *testing.T) {
	m := app(`"` + strings.Repeat("${v}", 100) + `"`)

	_, err := template.Expand(m, []template.Parameter{str("v")}, map[string]string{"v": strings.Repeat("x", 1000)}, limit)

	assert.ErrorContains(t, err, "larger than")
}

func TestExpand_LeavesKeysAlone(t *testing.T) {
	out, err := template.Expand("data:\n  ${v}: ${v}\n", []template.Parameter{str("v")}, map[string]string{"v": "k"}, limit)

	require.NoError(t, err)
	assert.Contains(t, out, "${v}: ")
}

func TestCheck(t *testing.T) {
	// A template is checked when it is registered, without values.
	require.NoError(t, check(app("${v}"), []template.Parameter{str("v")}, limit))
	assert.ErrorContains(t, check(app("${w}"), []template.Parameter{str("v")}, limit), "w")
	assert.ErrorContains(t, check("  :\n-", nil, limit), "yaml")
	assert.ErrorContains(t, check("", nil, limit), "no document")
	bad := template.Parameter{Name: "n", Type: template.Integer, Default: proto.String("x")}
	assert.ErrorContains(t, check(app("${n}"), []template.Parameter{bad}, limit), "integer")
}

func TestCheck_RefusesDeepNesting(t *testing.T) {
	deep := "data: " + strings.Repeat("[", 100) + strings.Repeat("]", 100) + "\n"

	assert.ErrorContains(t, check(deep, nil, limit), "nested")
}

func TestCheck_RefusesMergeKeys(t *testing.T) {
	m := "metadata: {name: a, <<: {project: other}}\n"

	assert.ErrorContains(t, check(m, nil, limit), "merge")
}

// YAML reads a leading zero as octal, which is not what was typed.
func TestExpand_WritesAnIntegerInDecimal(t *testing.T) {
	n := template.Parameter{Name: "n", Type: template.Integer}

	out, err := template.Expand("data: ${n}\n", []template.Parameter{n}, map[string]string{"n": "010"}, limit)

	require.NoError(t, err)
	assert.Equal(t, "data: 10\n", out)
}

// Within the depth limit, indentation still makes the output many times the
// input (each commented item gets its own line), so the encoder has to stop.
func TestCheck_StopsWritingAtTheLimit(t *testing.T) {
	const depth = 45
	m := "a: " + strings.Repeat("[", depth) + strings.Repeat("x, #c\n ", 8_000) + "x" + strings.Repeat("]", depth) + "\n"
	require.Less(t, len(m), limit)

	assert.ErrorContains(t, check(m, nil, limit), "larger than")
}

func check(manifest string, params []template.Parameter, maxBytes int) error {
	_, _, err := template.Check(manifest, params, maxBytes)
	return err
}

func TestCheck_ReportsWhetherEveryValueIsKnown(t *testing.T) {
	v := str("v")
	_, complete, err := template.Check(app("${v}"), []template.Parameter{v}, limit)
	require.NoError(t, err)
	assert.False(t, complete)

	def := "shop"
	v.Default = &def
	out, complete, err := template.Check(app("${v}"), []template.Parameter{v}, limit)
	require.NoError(t, err)
	assert.True(t, complete)
	assert.Contains(t, out, "shop")
}
