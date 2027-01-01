package envconfig

import (
	"testing"
	"time"
)

func TestOrDefault(t *testing.T) {
	t.Setenv("ENVCONFIG_TEST", "")
	if got := OrDefault("ENVCONFIG_TEST", "d"); got != "d" {
		t.Fatalf("empty: got %q, want d", got)
	}
	t.Setenv("ENVCONFIG_TEST", "v")
	if got := OrDefault("ENVCONFIG_TEST", "d"); got != "v" {
		t.Fatalf("set: got %q, want v", got)
	}
}

func TestPositiveDuration(t *testing.T) {
	for _, tc := range []struct {
		name, val string
		want      time.Duration
		wantErr   bool
	}{
		{"unset", "", time.Minute, false},
		{"valid", "30s", 30 * time.Second, false},
		{"zero", "0s", 0, true},
		{"negative", "-1s", 0, true},
		{"garbage", "abc", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENVCONFIG_TEST", tc.val)
			got, err := PositiveDuration("ENVCONFIG_TEST", time.Minute)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got (%v, %v), want (%v, err=%v)", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestPositiveInt(t *testing.T) {
	for _, tc := range []struct {
		name, val string
		want      int
		wantErr   bool
	}{
		{"unset", "", 7, false},
		{"valid", "3", 3, false},
		{"zero", "0", 0, true},
		{"negative", "-2", 0, true},
		{"garbage", "x", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENVCONFIG_TEST", tc.val)
			got, err := PositiveInt("ENVCONFIG_TEST", 7)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got (%v, %v), want (%v, err=%v)", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestNonNegativeInt(t *testing.T) {
	for _, tc := range []struct {
		name, val string
		want      int
		wantErr   bool
	}{
		{"unset", "", 7, false},
		{"valid", "3", 3, false},
		{"zero", "0", 0, false},
		{"negative", "-2", 0, true},
		{"garbage", "abc", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENVCONFIG_TEST", tc.val)
			got, err := NonNegativeInt("ENVCONFIG_TEST", 7)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got (%v, %v), want (%v, err=%v)", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestBool(t *testing.T) {
	const key = "ENVCONFIG_TEST_BOOL"
	t.Setenv(key, "")
	if got, err := Bool(key, true); err != nil || !got {
		t.Fatalf("unset: got %v, %v; want default true", got, err)
	}
	t.Setenv(key, "false")
	if got, err := Bool(key, true); err != nil || got {
		t.Fatalf("false: got %v, %v", got, err)
	}
	t.Setenv(key, "1")
	if got, err := Bool(key, false); err != nil || !got {
		t.Fatalf("1: got %v, %v", got, err)
	}
	t.Setenv(key, "maybe")
	if _, err := Bool(key, false); err == nil {
		t.Fatal("invalid value: want error")
	}
}

func TestFromReadsInjectedGetenv(t *testing.T) {
	env := map[string]string{"S": "v", "D": "45s", "I": "7", "N": "0", "B": "true", "BAD": "x"}
	src := From(func(k string) string { return env[k] })

	if got := src.OrDefault("S", "d"); got != "v" {
		t.Fatalf("OrDefault set: got %q", got)
	}
	if got := src.OrDefault("MISSING", "d"); got != "d" {
		t.Fatalf("OrDefault unset: got %q", got)
	}
	if got, err := src.PositiveDuration("D", time.Second); err != nil || got != 45*time.Second {
		t.Fatalf("PositiveDuration: got (%v, %v)", got, err)
	}
	if _, err := src.PositiveDuration("BAD", time.Second); err == nil {
		t.Fatal("PositiveDuration garbage: want error")
	}
	if got, err := src.PositiveInt("I", 1); err != nil || got != 7 {
		t.Fatalf("PositiveInt: got (%v, %v)", got, err)
	}
	if got, err := src.NonNegativeInt("N", 1); err != nil || got != 0 {
		t.Fatalf("NonNegativeInt: got (%v, %v)", got, err)
	}
	if got, err := src.Bool("B", false); err != nil || !got {
		t.Fatalf("Bool: got (%v, %v)", got, err)
	}
	if _, err := src.Bool("BAD", false); err == nil {
		t.Fatal("Bool garbage: want error")
	}
}
