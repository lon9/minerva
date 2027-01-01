## minerva-operator identity-providers create

Register a login identity provider (type oidc or github)

```
minerva-operator identity-providers create [flags]
```

### Options

```
      --base-url string             GitHub Enterprise Server base URL (github only)
      --client-id string            OAuth client id (required)
      --client-secret-file string   file holding the OAuth client secret, or - for stdin (required)
      --display-name string         name shown on the login screen
      --enabled                     enable the provider immediately (default true)
  -h, --help                        help for create
      --id string                   provider id, used in /iam/login?provider=<id> (required)
      --issuer string               OIDC issuer URL (oidc only)
      --scope strings               OAuth scope (repeatable)
      --type string                 oidc or github (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator identity-providers](minerva-operator_identity-providers.md)	 - Manage the login identity providers (ADR-0120)

