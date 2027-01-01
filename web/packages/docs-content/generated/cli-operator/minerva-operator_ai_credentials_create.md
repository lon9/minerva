## minerva-operator ai credentials create

Register the Operator credential (verified against the provider before it is saved)

```
minerva-operator ai credentials create [flags]
```

### Examples

```
  echo "$ANTHROPIC_API_KEY" | minerva-operator ai credentials create --provider anthropic \
      --fast-model claude-haiku-5-5 --smart-model claude-sonnet-5-5 --api-key-stdin
```

### Options

```
      --api-key-stdin        read the API key from stdin
      --base-url string      https endpoint of an openai-compatible provider (required for it, not allowed for anthropic)
      --fast-model string    model for light, frequent steps (required)
  -h, --help                 help for create
      --provider string      provider: "anthropic" or "openai-compatible" (required)
      --smart-model string   model for reasoning-heavy steps (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator ai credentials](minerva-operator_ai_credentials.md)	 - Manage the Operator LLM credential (bring your own key)

