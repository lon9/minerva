package statusauth

import (
	"context"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFromEnv_MissingVariablesAreAllNamed(t *testing.T) {
	_, err := FromEnv(context.Background(), "STORAGE_ADMIN", env(map[string]string{
		"STORAGE_ADMIN_JWT_ISSUER": "https://idp/",
	}))
	if err == nil {
		t.Fatal("FromEnv() = nil, want an error for missing variables")
	}
	for _, name := range []string{"STORAGE_ADMIN_JWKS_URL", "STORAGE_ADMIN_JWT_AUDIENCE"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "STORAGE_ADMIN_JWT_ISSUER") {
		t.Errorf("error %q names a variable that is set", err)
	}
}
