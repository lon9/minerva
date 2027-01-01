## minerva-operator organizations ensure-platform-membership

Add a principal as an owner of the platform Organization (idempotent)

### Synopsis

Adds the principal as an owner of the fixed platform Organization. Idempotent. Built for the bootstrap Operator's login path, so run it only when that membership is intended. Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied.

```
minerva-operator organizations ensure-platform-membership [flags]
```

### Options

```
  -h, --help               help for ensure-platform-membership
      --principal string   principal ID to make an owner (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator organizations](minerva-operator_organizations.md)	 - Query Organization membership (trusted system services only)

