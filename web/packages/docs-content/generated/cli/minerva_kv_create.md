## minerva kv create

Create a KV store (provisioning continues in the background)

```
minerva kv create [flags]
```

### Options

```
      --display-name string      human-readable name (defaults to --name)
      --environment string       owning Environment name or ID (default: the profile's default Environment)
      --eviction-policy string   when memory is full: allkeys-lru (default), volatile-lru or noeviction
  -h, --help                     help for create
      --name string              unique name in the Environment (required): a DNS-1035 label; immutable
      --plan string              size: nano, small or medium (required)
      --project string           owning Project name or ID (default: the profile's default Project)
      --wait                     wait for the KV store to become available; exits non-zero if it fails
      --wait-timeout duration    how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva kv](minerva_kv.md)	 - Manage in-memory KV stores (Valkey). Contents are never persisted

