## minerva-operator projects quota reserve

Reserve (positive delta) or return (negative delta) quota for a Project

### Synopsis

Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service. An Operator credential is refused with PermissionDenied. Normally called by the service that creates the resource, not by hand; use this for repairs. Delta 0 is rejected.

```
minerva-operator projects quota reserve [flags]
```

### Options

```
      --delta int32      units to reserve (positive) or return (negative) (required)
  -h, --help             help for reserve
      --kind string      quota kind, currently only "application" (required)
      --project string   Project ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects quota](minerva-operator_projects_quota.md)	 - Quota reservations (trusted system services only)

