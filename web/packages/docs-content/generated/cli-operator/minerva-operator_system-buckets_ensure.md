## minerva-operator system-buckets ensure

Create the caller's system bucket for a purpose if it does not exist (idempotent)

### Synopsis

Creates sys-<service>-<purpose> and prints its physical name. Purpose is lowercase letters and digits only. Versioning, once enabled, cannot be turned off (ADR-0065). Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied. The bucket is always the caller's own (sys-<service>-<purpose>); a service name cannot be chosen here.

```
minerva-operator system-buckets ensure [flags]
```

### Options

```
  -h, --help             help for ensure
      --purpose string   bucket purpose, lowercase letters and digits only, e.g. blobs (required)
      --versioning       enable object versioning (cannot be disabled later)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator system-buckets](minerva-operator_system-buckets.md)	 - Manage internal system buckets (trusted system services only, ADR-0092)

