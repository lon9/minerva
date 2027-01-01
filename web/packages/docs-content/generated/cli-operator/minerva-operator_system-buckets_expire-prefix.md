## minerva-operator system-buckets expire-prefix

Add a lifecycle rule that deletes objects under a prefix after N days (idempotent)

### Synopsis

Adds an expiry rule for objects under prefix in the caller's own bucket, used to clean up leftovers of deleted resources. The prefix must end in "/" and cannot be the whole bucket. The minimum granularity is one day. Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied. The bucket is always the caller's own (sys-<service>-<purpose>); a service name cannot be chosen here.

```
minerva-operator system-buckets expire-prefix [flags]
```

### Options

```
      --days int32       days until objects under the prefix expire, at least 1 (required)
  -h, --help             help for expire-prefix
      --prefix string    object key prefix ending in "/" (required)
      --purpose string   bucket purpose (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator system-buckets](minerva-operator_system-buckets.md)	 - Manage internal system buckets (trusted system services only, ADR-0092)

