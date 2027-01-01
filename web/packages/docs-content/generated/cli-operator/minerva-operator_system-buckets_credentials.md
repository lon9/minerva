## minerva-operator system-buckets credentials

Issue short-lived credentials for the caller's own system bucket (prints a secret)

### Synopsis

Returns temporary S3 credentials limited to the requested accesses (read, write, delete) on the caller's own bucket. The output contains a secret: a warning is printed to stderr first. Trusted system services only: the call succeeds only when the credential belongs to a registered trusted system service; an Operator credential is refused with PermissionDenied. The bucket is always the caller's own (sys-<service>-<purpose>); a service name cannot be chosen here.

```
minerva-operator system-buckets credentials [flags]
```

### Options

```
      --access strings   accesses to grant: read, write, delete (repeatable or comma-separated, required)
  -h, --help             help for credentials
      --purpose string   bucket purpose the credentials are for (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator system-buckets](minerva-operator_system-buckets.md)	 - Manage internal system buckets (trusted system services only, ADR-0092)

