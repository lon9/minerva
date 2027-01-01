package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/envconfig"
)

// envPositiveDuration parses key as a positive duration such as "30s",
// returning def if unset. Mirrors cmd/audit-admin/config.go's helper.
func envPositiveDuration(key string, def time.Duration) (time.Duration, error) {
	return envconfig.PositiveDuration(key, def)
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}

// envPipelineMultiplexOrDefault parses key as a valkey-go
// ClientOption.PipelineMultiplex value, returning def if unset. Valid range
// is 0-8 (valkey.MaxPipelineMultiplex) - unlike envPositiveIntOrDefault, 0 is
// a valid (and this repo's default, ADR-0032) value, not an error. Mirrors
// cmd/iam-authz/config.go's identical helper.
func envPipelineMultiplexOrDefault(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 8 {
		return 0, fmt.Errorf("invalid %s %q: must be an integer between 0 and 8", key, v)
	}
	return n, nil
}

// envPositiveIntOrDefault parses key as a positive integer, returning def if
// unset. Mirrors cmd/iam-authz/config.go's identical helper.
func envPositiveIntOrDefault(key string, def int) (int, error) {
	return envconfig.PositiveInt(key, def)
}

// splitCommaList parses a comma-separated env var into a slice, returning
// nil for an empty input rather than a one-element slice containing "" (so
// callers checking len() == 0 for "not configured" behave correctly).
func splitCommaList(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}
