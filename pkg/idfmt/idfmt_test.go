package idfmt

import "testing"

func TestIsULID(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"a canonical ULID", "01ARZ3NDEKTSV4RRFFQ69G5FAV", true},
		{"too short", "01ARZ3NDEKTSV4RRFFQ69G5FA", false},
		{"too long", "01ARZ3NDEKTSV4RRFFQ69G5FAVX", false},
		{"lowercase is rejected", "01arz3ndektsv4rrffq69g5fav", false},
		{"contains I", "01ARZ3NDEKTSV4RRFFQ69G5FAI", false},
		{"contains L", "01ARZ3NDEKTSV4RRFFQ69G5FAL", false},
		{"contains O", "01ARZ3NDEKTSV4RRFFQ69G5FAO", false},
		{"contains U", "01ARZ3NDEKTSV4RRFFQ69G5FAU", false},
		{"first character overflows 128 bits", "81ARZ3NDEKTSV4RRFFQ69G5FAV", false},
		{"empty string", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsULID(tc.in); got != tc.want {
				t.Fatalf("IsULID(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
