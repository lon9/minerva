## minerva-operator organizations members

List the principal IDs of an Organization's members (read-only)

### Synopsis

Lists member principal IDs, following pages. Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied.

```
minerva-operator organizations members [flags]
```

### Options

```
  -h, --help                  help for members
      --limit int             maximum number of results (0 = unlimited)
      --organization string   Organization ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator organizations](minerva-operator_organizations.md)	 - Query Organization membership (trusted system services only)

