## minerva-operator projects deletions

Inspect and repair Project deletions (cleanup tasks per service)

### Options

```
  -h, --help   help for deletions
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects](minerva-operator_projects.md)	 - Inspect Projects across the platform: state, deletions and owners
* [minerva-operator projects deletions get](minerva-operator_projects_deletions_get.md)	 - Show one Project's deletion: state, timestamps and every service cleanup task (read-only)
* [minerva-operator projects deletions list](minerva-operator_projects_deletions_list.md)	 - List Projects being deleted, with per-state task counts (read-only)
* [minerva-operator projects deletions retry](minerva-operator_projects_deletions_retry.md)	 - Re-run one FAILED Project deletion task
* [minerva-operator projects deletions skip](minerva-operator_projects_deletions_skip.md)	 - Mark one FAILED Project deletion task SKIPPED so the deletion can finish

