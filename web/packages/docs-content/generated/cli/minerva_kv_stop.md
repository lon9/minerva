## minerva kv stop

Stop a KV store; its contents are lost

```
minerva kv stop <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for stop
      --project string       owning Project name or ID (default: the profile's default Project)
  -y, --yes                  skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva kv](minerva_kv.md)	 - Manage in-memory KV stores (Valkey). Contents are never persisted

