package routing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAfterCheck(t *testing.T) {
	ok := DomainCheck{TXTOK: true, TargetOK: true}
	tests := []struct {
		name  string
		state State
		check DomainCheck
		age   time.Duration
		want  State
	}{
		{"pending with both ok provisions", StatePendingDNS, ok, time.Hour, StateProvisioning},
		{"pending with txt only stays", StatePendingDNS, DomainCheck{TXTOK: true}, time.Hour, StatePendingDNS},
		{"pending with target only stays", StatePendingDNS, DomainCheck{TargetOK: true}, time.Hour, StatePendingDNS},
		{"pending past 7 days expires", StatePendingDNS, DomainCheck{}, PendingExpiry, StateExpired},
		{"pending past 7 days but verified provisions", StatePendingDNS, ok, 8 * 24 * time.Hour, StateProvisioning},
		{"active with both ok stays", StateActive, ok, time.Hour, StateActive},
		{"active with txt lost is misconfigured", StateActive, DomainCheck{TargetOK: true}, time.Hour, StateDNSMisconfigured},
		{"active with target lost is misconfigured", StateActive, DomainCheck{TXTOK: true}, time.Hour, StateDNSMisconfigured},
		{"misconfigured recovers", StateDNSMisconfigured, ok, time.Hour, StateActive},
		{"misconfigured stays", StateDNSMisconfigured, DomainCheck{}, time.Hour, StateDNSMisconfigured},
		{"provisioning is unaffected by a check", StateProvisioning, DomainCheck{}, time.Hour, StateProvisioning},
		{"deleting is unaffected by a check", StateDeleting, ok, time.Hour, StateDeleting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, AfterCheck(tt.state, tt.check, tt.age))
		})
	}
}

func TestNextCheckDelay(t *testing.T) {
	tests := []struct {
		name  string
		state State
		age   time.Duration
		want  time.Duration
	}{
		{"first minute", StatePendingDNS, 0, time.Minute},
		{"within first 30 minutes", StatePendingDNS, 29 * time.Minute, time.Minute},
		{"backoff starts after 30 minutes", StatePendingDNS, 30 * time.Minute, 2 * time.Minute},
		{"backoff doubles with age", StatePendingDNS, 2 * time.Hour, 8 * time.Minute},
		{"capped at one hour", StatePendingDNS, 3 * 24 * time.Hour, time.Hour},
		{"active rechecks daily", StateActive, 40 * 24 * time.Hour, 24 * time.Hour},
		{"misconfigured rechecks daily", StateDNSMisconfigured, time.Hour, 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, NextCheckDelay(tt.state, tt.age))
		})
	}
}

func TestState_HoldsHostname(t *testing.T) {
	held := []State{StateProvisioning, StateActive, StateDNSMisconfigured, StateFailed, StateDeleting}
	free := []State{StatePendingDNS, StateExpired, StateReleased}
	for _, s := range held {
		require.True(t, s.HoldsHostname(), s)
	}
	for _, s := range free {
		require.False(t, s.HoldsHostname(), s)
	}
}
