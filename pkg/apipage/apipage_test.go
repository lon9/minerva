package apipage

import "testing"

func TestClamp(t *testing.T) {
	cases := []struct {
		name         string
		in, def, max int
		want         int
	}{
		{"zero uses the default", 0, 50, 200, 50},
		{"negative uses the default", -5, 50, 200, 50},
		{"within range is kept", 7, 50, 200, 7},
		{"the maximum is kept", 200, 50, 200, 200},
		{"above the maximum is capped", 201, 50, 200, 200},
		{"a different default/max pair", 0, 10, 20, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Clamp(tc.in, tc.def, tc.max); got != tc.want {
				t.Fatalf("Clamp(%d, %d, %d) = %d, want %d", tc.in, tc.def, tc.max, got, tc.want)
			}
		})
	}
}
