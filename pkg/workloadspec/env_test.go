package workloadspec_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadspec"
)

func TestValidateEnv(t *testing.T) {
	tooMany := make([]paasv1beta1.EnvVar, 129)
	for i := range tooMany {
		tooMany[i] = paasv1beta1.EnvVar{Name: "V" + strings.Repeat("x", i%5) + string(rune('A'+i%26)) + strings.Repeat("y", i/26)}
	}
	cases := map[string]struct {
		env     []paasv1beta1.EnvVar
		wantErr string
	}{
		"empty is fine":      {nil, ""},
		"valid names":        {[]paasv1beta1.EnvVar{{Name: "A_1", Value: "x"}, {Name: "_b"}}, ""},
		"leading digit":      {[]paasv1beta1.EnvVar{{Name: "1A"}}, "not a valid environment variable name"},
		"hyphen":             {[]paasv1beta1.EnvVar{{Name: "A-B"}}, "not a valid environment variable name"},
		"duplicate":          {[]paasv1beta1.EnvVar{{Name: "A"}, {Name: "A"}}, "duplicated"},
		"value too long":     {[]paasv1beta1.EnvVar{{Name: "A", Value: strings.Repeat("v", 4097)}}, "exceeds 4096 bytes"},
		"too many variables": {tooMany, "at most 128"},
		"reserved prefix":    {[]paasv1beta1.EnvVar{{Name: "MINERVA_PROJECT_ID", Value: "p2"}}, "reserved"},
		"reserved any name":  {[]paasv1beta1.EnvVar{{Name: "MINERVA_ANYTHING"}}, "reserved"},
		"lookalike is fine":  {[]paasv1beta1.EnvVar{{Name: "MINERVAX"}, {Name: "TARGET_PROJECT_ID"}}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := workloadspec.ValidateEnv(tc.env)

			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}
