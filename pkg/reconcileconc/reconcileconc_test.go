package reconcileconc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		vars    map[string]string
		ctrl    string
		want    int
		wantErr bool
	}{
		{"unset keeps controller-runtime's one worker", nil, "application", 1, false},
		{"global default applies", map[string]string{"RECONCILE_CONCURRENCY": "4"}, "application", 4, false},
		{"per-controller overrides global", map[string]string{"RECONCILE_CONCURRENCY": "4", "RECONCILE_CONCURRENCY_APPLICATION": "8"}, "application", 8, false},
		{"per-controller does not leak to others", map[string]string{"RECONCILE_CONCURRENCY_APPLICATION": "8"}, "environment", 1, false},
		{"dash in the name becomes underscore", map[string]string{"RECONCILE_CONCURRENCY_CUSTOM_DOMAIN": "3"}, "custom-domain", 3, false},
		{"whitespace is trimmed", map[string]string{"RECONCILE_CONCURRENCY": " 2 "}, "job", 2, false},
		{"zero is rejected", map[string]string{"RECONCILE_CONCURRENCY": "0"}, "job", 0, true},
		{"negative is rejected", map[string]string{"RECONCILE_CONCURRENCY_JOB": "-1"}, "job", 0, true},
		{"non-number is rejected", map[string]string{"RECONCILE_CONCURRENCY": "many"}, "job", 0, true},
		{"above the cap is rejected", map[string]string{"RECONCILE_CONCURRENCY": "1000"}, "job", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromEnv(env(tt.vars), tt.ctrl)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestOptions_setsWorkerCount(t *testing.T) {
	require.Equal(t, 5, Options(5).MaxConcurrentReconciles)
}
