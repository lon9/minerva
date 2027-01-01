## minerva-operator projects missing

List which Project and Environment IDs no longer exist (read-only)

### Synopsis

Batch existence check. A Project that is being deleted or was deleted counts as missing. At most 500 IDs per list per call. Only succeeds when the credential is an Operator or a registered trusted system service.

```
minerva-operator projects missing [flags]
```

### Options

```
      --environment strings   Environment ID to check (repeatable or comma-separated)
  -h, --help                  help for missing
      --project strings       Project ID to check (repeatable or comma-separated)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects](minerva-operator_projects.md)	 - Inspect Projects across the platform: state, deletions and owners

