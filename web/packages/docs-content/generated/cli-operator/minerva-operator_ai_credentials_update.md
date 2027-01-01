## minerva-operator ai credentials update

Change the credential's endpoint or models, or replace its key

### Synopsis

Change the credential. Without --api-key-stdin the stored key is kept. The server re-verifies the
credential when the key, endpoint or models change and saves nothing if that fails.

```
minerva-operator ai credentials update <id> [flags]
```

### Options

```
      --api-key-stdin        replace the API key with the one read from stdin
      --base-url string      https endpoint (openai-compatible only)
      --fast-model string    model for light, frequent steps (required)
  -h, --help                 help for update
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

