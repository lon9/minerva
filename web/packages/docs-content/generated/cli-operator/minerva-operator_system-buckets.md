## minerva-operator system-buckets

Manage internal system buckets (trusted system services only, ADR-0092)

### Options

```
  -h, --help   help for system-buckets
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator](minerva-operator.md)	 - minerva-operator is the CLI for minerva Platform Operators
* [minerva-operator system-buckets credentials](minerva-operator_system-buckets_credentials.md)	 - Issue short-lived credentials for the caller's own system bucket (prints a secret)
* [minerva-operator system-buckets ensure](minerva-operator_system-buckets_ensure.md)	 - Create the caller's system bucket for a purpose if it does not exist (idempotent)
* [minerva-operator system-buckets expire-prefix](minerva-operator_system-buckets_expire-prefix.md)	 - Add a lifecycle rule that deletes objects under a prefix after N days (idempotent)

