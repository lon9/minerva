## minerva-operator projects deletions list

List Projects being deleted, with per-state task counts (read-only)

### Synopsis

Lists Projects in DELETE_REQUESTED, DELETING or DELETED, optionally filtered by --state. A Project with a non-zero FAILED count needs `projects deletions retry` or `skip`. Only succeeds when the credential is an Operator or a registered trusted system service.

```
minerva-operator projects deletions list [flags]
```

### Options

```
  -h, --help            help for list
      --limit int       maximum number of results (0 = unlimited)
      --state strings   delete_requested, deleting or deleted (repeatable); default: all three
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects deletions](minerva-operator_projects_deletions.md)	 - Inspect and repair Project deletions (cleanup tasks per service)

