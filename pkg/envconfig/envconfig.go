// Package envconfig holds the environment-variable parsing helpers that the
// cmd/* entrypoints share.
package envconfig

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Source reads environment variables through an injectable lookup, so a
// loadConfig(getenv func(string) string) can use the same parsing as the
// os.Getenv-backed package functions below.
type Source func(string) string

// From wraps getenv, such as the one a config test substitutes.
func From(getenv func(string) string) Source { return Source(getenv) }

// OrDefault returns the value of key, or def when key is unset or empty.
func (s Source) OrDefault(key, def string) string {
	if v := s(key); v != "" {
		return v
	}
	return def
}

// PositiveDuration parses key as a positive time.Duration, returning def when
// key is unset or empty.
func (s Source) PositiveDuration(key string, def time.Duration) (time.Duration, error) {
	v := s(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive duration such as 30s", key, v)
	}
	return d, nil
}

// PositiveInt parses key as a positive int, returning def when key is unset or
// empty.
func (s Source) PositiveInt(key string, def int) (int, error) {
	v := s(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive integer", key, v)
	}
	return n, nil
}

// NonNegativeInt parses key as an int of 0 or more, returning def when key is
// unset or empty.
func (s Source) NonNegativeInt(key string, def int) (int, error) {
	v := s(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid %s %q: must be 0 or a positive integer", key, v)
	}
	return n, nil
}

// Bool parses key via strconv.ParseBool, returning def when key is unset or
// empty.
func (s Source) Bool(key string, def bool) (bool, error) {
	v := s(key)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("invalid %s %q: must be a boolean", key, v)
	}
	return b, nil
}

var process = From(os.Getenv)

// OrDefault returns the value of key, or def when key is unset or empty.
func OrDefault(key, def string) string { return process.OrDefault(key, def) }

// PositiveDuration parses key as a positive time.Duration, returning def when
// key is unset or empty.
func PositiveDuration(key string, def time.Duration) (time.Duration, error) {
	return process.PositiveDuration(key, def)
}

// PositiveInt parses key as a positive int, returning def when key is unset or
// empty.
func PositiveInt(key string, def int) (int, error) { return process.PositiveInt(key, def) }

// NonNegativeInt parses key as an int that may be 0, returning def when key is
// unset or empty.
func NonNegativeInt(key string, def int) (int, error) { return process.NonNegativeInt(key, def) }

// Bool parses key as a boolean, returning def when key is unset or empty.
func Bool(key string, def bool) (bool, error) { return process.Bool(key, def) }
