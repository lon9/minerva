## minerva-operator organizations check-membership

Report whether a principal is a member of an Organization (read-only)

### Synopsis

Prints "true <role>" (role is owner or member) or "false". Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied.

```
minerva-operator organizations check-membership [flags]
```

### Options

```
  -h, --help                  help for check-membership
      --organization string   Organization ID (required)
      --principal string      principal ID to check (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator organizations](minerva-operator_organizations.md)	 - Query Organization membership (trusted system services only)

