package llm

import (
	"context"
	"fmt"
	"strings"
)

// Provider names as stored on a credential.
const (
	ProviderAnthropic        = "anthropic"
	ProviderOpenAICompatible = "openai_compatible"
)

// pingMaxTokens keeps the connectivity probe to about one token of output.
const pingMaxTokens = 1

// New returns the adapter for provider.
func New(provider string, cfg Config) (Client, error) {
	switch provider {
	case ProviderAnthropic:
		return NewAnthropic(cfg)
	case ProviderOpenAICompatible:
		return NewOpenAICompatible(cfg)
	default:
		return nil, fmt.Errorf("llm: unknown provider %q", provider)
	}
}

// Ping makes the smallest possible request to confirm the endpoint, key and
// model work together.
func Ping(ctx context.Context, c Client, model string) error {
	_, err := c.Complete(ctx, Request{
		Model:     model,
		Messages:  []Message{{Role: RoleUser, Text: "ping"}},
		MaxTokens: pingMaxTokens,
	})
	return err
}

// Support is a tri-state: a model name we have no data for is Unknown, which is
// not the same as unsupported.
type Support int

const (
	SupportUnknown Support = iota
	SupportYes
	SupportNo
)

// Capability describes what a model can do. ContextTokens is 0 when unknown.
type Capability struct {
	ToolUse       Support
	Streaming     Support
	ContextTokens int
}

// capabilityRule matches a model name prefix. The first matching rule wins, so
// narrower prefixes come first. The values are initial estimates from vendor
// documentation; they are refined by real-model checks (TODO S6).
type capabilityRule struct {
	prefix string
	cap    Capability
}

var openAICapabilities = []capabilityRule{
	{"gpt-3.5-turbo-instruct", Capability{ToolUse: SupportNo, Streaming: SupportYes}},
	{"text-embedding", Capability{ToolUse: SupportNo, Streaming: SupportNo}},
	{"gpt-3.5-turbo", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 16000}},
	{"gpt-4o", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 128000}},
	{"gpt-4.1", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 1000000}},
	{"gpt-5", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 400000}},
	{"gemini-", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 1000000}},
	{"o1", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 200000}},
	{"o3", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 200000}},
	{"o4", Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 200000}},
}

// LookupCapability returns what is known about model on provider.
func LookupCapability(provider, model string) Capability {
	switch provider {
	case ProviderAnthropic:
		return Capability{ToolUse: SupportYes, Streaming: SupportYes, ContextTokens: 200000}
	case ProviderOpenAICompatible:
		name := strings.ToLower(model)
		for _, r := range openAICapabilities {
			if strings.HasPrefix(name, r.prefix) {
				return r.cap
			}
		}
	}
	return Capability{}
}

// Warnings lists registration-time notices for model. They never block saving:
// a feature re-checks the capability when it runs.
func Warnings(provider, model string) []string {
	switch LookupCapability(provider, model).ToolUse {
	case SupportNo:
		return []string{fmt.Sprintf("model %q does not support tool use; features that call tools will not run with it", model)}
	case SupportUnknown:
		return []string{fmt.Sprintf("tool use support for model %q is not verified", model)}
	}
	return nil
}
