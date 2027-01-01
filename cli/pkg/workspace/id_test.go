package workspace

import "testing"

func TestIsWorkspaceID(t *testing.T) {
	tests := []struct {
		name string
		ref  string
		want bool
	}{
		{"well-formed id", "ws-abcde12345", true},
		{"name", "my-workspace", false},
		{"wrong prefix", "app-abcde12345", false},
		{"suffix too short", "ws-abcde1234", false},
		{"suffix too long", "ws-abcde123456", false},
		{"uppercase", "ws-ABCDE12345", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWorkspaceID(tt.ref); got != tt.want {
				t.Errorf("isWorkspaceID(%q) = %v, want %v", tt.ref, got, tt.want)
			}
		})
	}
}
