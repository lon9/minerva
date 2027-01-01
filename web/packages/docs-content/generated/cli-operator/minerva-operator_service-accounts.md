## minerva-operator service-accounts

Manage internal system ServiceAccounts (ADR-0026)

### Options

```
  -h, --help   help for service-accounts
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator](minerva-operator.md)	 - minerva-operator is the CLI for minerva Platform Operators
* [minerva-operator service-accounts create](minerva-operator_service-accounts_create.md)	 - Idempotently create (or find, by name) an internal ServiceAccount
* [minerva-operator service-accounts list](minerva-operator_service-accounts_list.md)	 - List internal ServiceAccounts
* [minerva-operator service-accounts list-project](minerva-operator_service-accounts_list-project.md)	 - List the ServiceAccounts owned by a given Project
* [minerva-operator service-accounts rotate-secret](minerva-operator_service-accounts_rotate-secret.md)	 - Reissue the given ServiceAccount's Hydra client_secret

