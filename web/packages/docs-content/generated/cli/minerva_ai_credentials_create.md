## minerva ai credentials create

Register an LLM credential (verified against the provider before it is saved)

```
minerva ai credentials create [flags]
```

### Examples

```
  echo "$ANTHROPIC_API_KEY" | minerva ai credentials create --organization ORG --provider anthropic \
      --fast-model claude-haiku-5-5 --smart-model claude-sonnet-5-5 --api-key-stdin
```

### Options

```
      --api-key-stdin         read the API key from stdin
      --base-url string       https endpoint of the provider (required for openai-compatible; optional for anthropic, which defaults to api.anthropic.com)
      --fast-model string     model for light, frequent steps (required)
  -h, --help                  help for create
      --organization string   Organization ID (use this or --project)
      --project string        Project (use this or --organization) (name or ID)
      --provider string       provider: "anthropic" or "openai-compatible" (required)
      --smart-model string    model for reasoning-heavy steps (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva ai credentials](minerva_ai_credentials.md)	 - Manage the LLM credentials (bring your own key) of an Organization or Project

