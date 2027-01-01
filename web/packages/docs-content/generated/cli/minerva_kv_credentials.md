## minerva kv credentials

Read or rotate a KV store's credentials

### Options

```
  -h, --help   help for credentials
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva kv](minerva_kv.md)	 - Manage in-memory KV stores (Valkey). Contents are never persisted
* [minerva kv credentials read](minerva_kv_credentials_read.md)	 - Print the password in plaintext (every call is audited)
* [minerva kv credentials rotate](minerva_kv_credentials_rotate.md)	 - Replace the password; the KV store restarts and its contents are lost

