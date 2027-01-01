package ai

import (
	"fmt"
	"strings"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

const (
	providerAnthropic        = "anthropic"
	providerOpenAICompatible = "openai-compatible"
	scopeOrganization        = "organization"
	scopeProject             = "project"
	scopeOperator            = "operator"
)

func parseProvider(s string) (aiv1.AiProvider, error) {
	switch s {
	case providerAnthropic:
		return aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, nil
	case providerOpenAICompatible:
		return aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, nil
	default:
		return 0, fmt.Errorf("--provider %q: want %q or %q", s, providerAnthropic, providerOpenAICompatible)
	}
}

func providerName(p aiv1.AiProvider) string {
	switch p {
	case aiv1.AiProvider_AI_PROVIDER_ANTHROPIC:
		return providerAnthropic
	case aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE:
		return providerOpenAICompatible
	default:
		return strings.ToLower(strings.TrimPrefix(p.String(), "AI_PROVIDER_"))
	}
}

func scopeName(s aiv1.AiCredentialScope) string {
	switch s {
	case aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION:
		return scopeOrganization
	case aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT:
		return scopeProject
	case aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR:
		return scopeOperator
	default:
		return strings.ToLower(strings.TrimPrefix(s.String(), "AI_CREDENTIAL_SCOPE_"))
	}
}

// credentialRow is the output shape of a credential. It has no key field at
// all: the server only says whether one is set.
type credentialRow struct {
	ID             string   `json:"id" yaml:"id"`
	Scope          string   `json:"scope" yaml:"scope"`
	ScopeID        string   `json:"scopeId,omitempty" yaml:"scopeId,omitempty"`
	Provider       string   `json:"provider" yaml:"provider"`
	BaseURL        string   `json:"baseUrl,omitempty" yaml:"baseUrl,omitempty"`
	APIKeySet      bool     `json:"apiKeySet" yaml:"apiKeySet"`
	FastModel      string   `json:"fastModel" yaml:"fastModel"`
	SmartModel     string   `json:"smartModel" yaml:"smartModel"`
	Enabled        bool     `json:"enabled" yaml:"enabled"`
	LastVerifyTime string   `json:"lastVerifyTime,omitempty" yaml:"lastVerifyTime,omitempty"`
	LastError      string   `json:"lastError,omitempty" yaml:"lastError,omitempty"`
	Warnings       []string `json:"warnings,omitempty" yaml:"warnings,omitempty"`
}

func toRow(c *aiv1.AiCredential) credentialRow {
	return credentialRow{
		ID:             c.AiCredentialId,
		Scope:          scopeName(c.Scope),
		ScopeID:        c.ScopeId,
		Provider:       providerName(c.Provider),
		BaseURL:        c.BaseUrl,
		APIKeySet:      c.ApiKeySet,
		FastModel:      c.FastModel,
		SmartModel:     c.SmartModel,
		Enabled:        c.Enabled,
		LastVerifyTime: cmdutil.FormatTime(c.LastVerifyTime),
		LastError:      c.LastError,
		Warnings:       c.Warnings,
	}
}

func toRows(cs []*aiv1.AiCredential) []credentialRow {
	rows := make([]credentialRow, 0, len(cs))
	for _, c := range cs {
		rows = append(rows, toRow(c))
	}
	return rows
}

var credentialColumns = []cmdutil.Column[credentialRow]{
	{Header: "ID", Value: func(r credentialRow) string { return r.ID }},
	{Header: "SCOPE", Value: func(r credentialRow) string { return r.Scope }},
	{Header: "PROVIDER", Value: func(r credentialRow) string { return r.Provider }},
	{Header: "FAST MODEL", Value: func(r credentialRow) string { return r.FastModel }},
	{Header: "SMART MODEL", Value: func(r credentialRow) string { return r.SmartModel }},
	{Header: "ENABLED", Value: func(r credentialRow) string { return fmt.Sprint(r.Enabled) }},
	{Header: "VERIFIED", Value: func(r credentialRow) string { return r.LastVerifyTime }},
	{Header: "LAST ERROR", Value: func(r credentialRow) string { return r.LastError }},
}
