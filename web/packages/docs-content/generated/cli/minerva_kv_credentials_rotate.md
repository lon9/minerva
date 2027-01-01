## minerva kv credentials rotate

Replace the password; the KV store restarts and its contents are lost

### Synopsis

Replace the password. The Valkey Pod restarts to load it, which drops every key. Workloads holding the old
password fail to connect until they restart; the ConfigRevisions that reference the store are listed afterwards.

```
minerva kv credentials rotate <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for rotate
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

* [minerva kv credentials](minerva_kv_credentials.md)	 - Read or rotate a KV store's credentials

