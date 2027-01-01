## minerva organizations create

Create an Organization

```
minerva organizations create [flags]
```

### Options

```
  -h, --help                help for create
      --name string         Organization name (required)
      --request-id string   Idempotency key (at most 128 characters): retrying with the same value returns the organization the first call created
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva organizations](minerva_organizations.md)	 - Create and manage Organizations and their members

