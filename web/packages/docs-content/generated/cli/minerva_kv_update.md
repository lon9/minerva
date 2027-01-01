## minerva kv update

Change a KV store's display name, plan or eviction policy

### Synopsis

Change only the settings whose flags are given. A new plan or eviction policy recreates the Valkey Pod,
which drops every key: a KV store is never persisted.

```
minerva kv update <name-or-id> [flags]
```

### Options

```
      --display-name string      new display name (the name cannot be changed)
      --environment string       owning Environment name or ID (default: the profile's default Environment)
      --eviction-policy string   new policy: allkeys-lru, volatile-lru or noeviction (drops the contents)
  -h, --help                     help for update
      --plan string              new plan: nano, small or medium (drops the contents)
      --project string           owning Project name or ID (default: the profile's default Project)
  -y, --yes                      skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva kv](minerva_kv.md)	 - Manage in-memory KV stores (Valkey). Contents are never persisted

