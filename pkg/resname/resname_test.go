package resname_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/resname"
)

func TestValidate_AcceptsDNS1035Labels(t *testing.T) {
	for _, name := range []string{"a", "web", "my-app", "a1", "app-2-b", strings.Repeat("a", resname.MaxLength)} {
		t.Run(name, func(t *testing.T) {
			// Act
			err := resname.Validate(name)

			// Assert
			require.NoError(t, err)
		})
	}
}

func TestValidate_RejectsEverythingElse(t *testing.T) {
	tests := map[string]string{
		"empty":           "",
		"uppercase":       "MyApp",
		"leading digit":   "1app",
		"underscore":      "my_app",
		"leading hyphen":  "-app",
		"trailing hyphen": "app-",
		"dot":             "my.app",
		"space":           "my app",
		"slash":           "a/b",
		"unicode":         "アプリ",
		"too long":        strings.Repeat("a", resname.MaxLength+1),
	}
	for label, name := range tests {
		t.Run(label, func(t *testing.T) {
			// Act
			err := resname.Validate(name)

			// Assert
			require.ErrorIs(t, err, resname.ErrInvalid)
		})
	}
}
