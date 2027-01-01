## minerva kv

Manage in-memory KV stores (Valkey). Contents are never persisted

### Options

```
  -h, --help   help for kv
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva kv connection](minerva_kv_connection.md)	 - Show how to reach a KV store (no password; TLS only, reachable only from inside the Environment)
* [minerva kv create](minerva_kv_create.md)	 - Create a KV store (provisioning continues in the background)
* [minerva kv credentials](minerva_kv_credentials.md)	 - Read or rotate a KV store's credentials
* [minerva kv delete](minerva_kv_delete.md)	 - Delete a KV store
* [minerva kv get](minerva_kv_get.md)	 - Show a KV store
* [minerva kv list](minerva_kv_list.md)	 - List KV stores in an Environment
* [minerva kv start](minerva_kv_start.md)	 - Start a stopped KV store (it comes back empty)
* [minerva kv stop](minerva_kv_stop.md)	 - Stop a KV store; its contents are lost
* [minerva kv update](minerva_kv_update.md)	 - Change a KV store's display name, plan or eviction policy

