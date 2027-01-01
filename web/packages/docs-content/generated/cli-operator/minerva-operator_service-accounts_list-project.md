## minerva-operator service-accounts list-project

List the ServiceAccounts owned by a given Project

### Synopsis

List the ServiceAccounts owned by any Project, not only the internal one. Use it to find a tenant
Project's automation account, for example to pick an OPERATOR-scope notification recipient. Returns no credentials.

```
minerva-operator service-accounts list-project [flags]
```

### Options

```
  -h, --help                help for list-project
      --limit int           maximum number of results (0 = unlimited)
      --project-id string   Project ID that owns the ServiceAccounts (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator service-accounts](minerva-operator_service-accounts.md)	 - Manage internal system ServiceAccounts (ADR-0026)

