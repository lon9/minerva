package ai

import (
	"testing"
	"time"

	"github.com/lon9/minerva/db/airepo"
)

func TestToProto_WarnsOncePerModelWithoutToolUse(t *testing.T) {
	tests := []struct {
		name      string
		row       airepo.Credential
		wantCount int
	}{
		{"supported models give no warnings", airepo.Credential{Provider: airepo.ProviderAnthropic, FastModel: "claude-a", SmartModel: "claude-b"}, 0},
		{"unsupported model warns", airepo.Credential{Provider: airepo.ProviderOpenAICompatible, FastModel: "gpt-3.5-turbo-instruct", SmartModel: "gpt-4o"}, 1},
		{"same unsupported model for both tiers warns once", airepo.Credential{Provider: airepo.ProviderOpenAICompatible, FastModel: "text-embedding-3-small", SmartModel: "text-embedding-3-small"}, 1},
		{"unknown models warn per distinct model", airepo.Credential{Provider: airepo.ProviderOpenAICompatible, FastModel: "llama3:8b", SmartModel: "llama3:70b"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.row.CreatedAt, tt.row.UpdatedAt = time.Now(), time.Now()

			got := toProto(tt.row).Warnings

			if len(got) != tt.wantCount {
				t.Fatalf("warnings = %v, want %d", got, tt.wantCount)
			}
		})
	}
}
