package natsaccount_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
)

func TestValidateName_AcceptsLowercaseDnsLabelStyleNames(t *testing.T) {
	for _, name := range []string{"a", "orders", "order-events", "a1", "a-1-b", "x" + strings.Repeat("y", 61) + "z"} {
		require.NoError(t, natsaccount.ValidateName(name), name)
	}
}

// 名前はsubject・Stream名・Consumer名に埋め込まれるので、トークン区切り(.)、
// ワイルドカード(* >)、空白、制御文字、大文字、非ASCIIは1文字も通してはならない。
func TestValidateName_RejectsAnythingThatCouldInjectIntoASubject(t *testing.T) {
	cases := map[string]string{
		"empty":             "",
		"dot":               "a.b",
		"trailing dot":      "orders.",
		"star":              "a*",
		"lone star":         "*",
		"gt":                ">",
		"gt suffix":         "orders.>",
		"space":             "a b",
		"newline":           "a\nb",
		"trailing newline":  "orders\n",
		"carriage return":   "a\rb",
		"tab":               "a\tb",
		"nul":               "a\x00b",
		"uppercase":         "Orders",
		"underscore":        "a_b",
		"dollar":            "$JS",
		"slash":             "a/b",
		"leading digit":     "1a",
		"leading hyphen":    "-a",
		"trailing hyphen":   "a-",
		"non-ascii":         "注文",
		"fullwidth letters": "ａｂｃ",
		"too long":          "a" + strings.Repeat("b", 63),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, natsaccount.ValidateName(input), natsaccount.ErrInvalidName)
		})
	}
}
