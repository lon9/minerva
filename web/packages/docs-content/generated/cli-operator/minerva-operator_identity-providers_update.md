## minerva-operator identity-providers update

Update a login identity provider (source=api only)

```
minerva-operator identity-providers update [flags]
```

### Options

```
      --base-url string             GitHub Enterprise Server base URL
      --client-id string            OAuth client id
      --client-secret-file string   file holding the new OAuth client secret, or - for stdin (omit to keep the stored secret)
      --display-name string         name shown on the login screen
  -h, --help                        help for update
      --id string                   provider id (required)
      --issuer string               OIDC issuer URL
      --scope strings               OAuth scope (repeatable; replaces the current scopes)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator identity-providers](minerva-operator_identity-providers.md)	 - Manage the login identity providers (ADR-0120)

