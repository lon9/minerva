## minerva-operator projects deletions get

Show one Project's deletion: state, timestamps and every service cleanup task (read-only)

### Synopsis

Prints each cleanup task with its stage, state, attempts and last error, then the dependency edges between tasks. Returns NOT_FOUND for an ACTIVE or unknown Project. Only succeeds when the credential is an Operator or a registered trusted system service.

```
minerva-operator projects deletions get [flags]
```

### Options

```
  -h, --help             help for get
      --project string   Project ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects deletions](minerva-operator_projects_deletions.md)	 - Inspect and repair Project deletions (cleanup tasks per service)

