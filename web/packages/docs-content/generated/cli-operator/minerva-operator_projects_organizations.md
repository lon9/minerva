## minerva-operator projects organizations

Resolve the owning Organization of each Project (read-only)

### Synopsis

Batch lookup of Project to Organization. Projects whose owner is unknown are omitted. Deleted Projects still resolve. At most 500 IDs per call. Only succeeds when the credential is an Operator or a registered trusted system service.

```
minerva-operator projects organizations [flags]
```

### Options

```
  -h, --help              help for organizations
      --project strings   Project ID to resolve (repeatable or comma-separated)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects](minerva-operator_projects.md)	 - Inspect Projects across the platform: state, deletions and owners

