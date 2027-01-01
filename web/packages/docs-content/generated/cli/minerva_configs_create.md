## minerva configs create

Create the next immutable revision of a config

### Synopsis

Create the next revision of the named config. A new name starts at revision 1.
Pass the printed revision name to --config of `releases create` or `functions deploy`.
Secret values are not given here: store them with `secrets versions add` and reference a version with --secret-ref.

```
minerva configs create <config-name> [flags]
```

### Options

```
      --data stringArray           non-secret NAME=VALUE (repeatable)
      --database-ref stringArray   expose a Database credential as NAME=DATABASE_ID:KEY (repeatable)
      --environment string         owning Environment name or ID (default: the profile's default Environment)
  -h, --help                       help for create
      --kv-ref stringArray         expose a KVStore connection value as NAME=KV_ID:KEY (repeatable; KEY is uri, host, port, password or ca.crt). The store's contents are lost when it restarts or its password is rotated
      --project string             owning Project name or ID (default: the profile's default Project)
      --secret-ref stringArray     expose a secret version as NAME=SECRET:VERSION (repeatable). The value is copied now, with your own secret.versions.access permission
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva configs](minerva_configs.md)	 - Create, inspect and delete Config revisions (environment variables for Releases and Functions)

