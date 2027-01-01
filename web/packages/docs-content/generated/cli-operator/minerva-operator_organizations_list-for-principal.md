## minerva-operator organizations list-for-principal

List the Organizations a principal belongs to (read-only)

### Synopsis

Reverse lookup of membership. Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied.

```
minerva-operator organizations list-for-principal [flags]
```

### Options

```
  -h, --help               help for list-for-principal
      --principal string   principal ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator organizations](minerva-operator_organizations.md)	 - Query Organization membership (trusted system services only)

