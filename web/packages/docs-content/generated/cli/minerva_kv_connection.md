## minerva kv connection

Show how to reach a KV store (no password; TLS only, reachable only from inside the Environment)

### Synopsis

Show the host, port, user and rediss:// URI of a KV store. The server certificate is signed by the CA in
the JSON output (`-o json`, field ca_cert), which clients must trust. The password is never shown here.

```
minerva kv connection <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for connection
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva kv](minerva_kv.md)	 - Manage in-memory KV stores (Valkey). Contents are never persisted

