## minerva-operator projects deletions skip

Mark one FAILED Project deletion task SKIPPED so the deletion can finish

### Synopsis

Marks a FAILED cleanup task SKIPPED and moves the deletion on, without that service's cleanup having run. Leftover resources owned by that service may remain; use only when the task cannot succeed. --reason is required and goes to the audit log. Fails with FAILED_PRECONDITION for any state other than FAILED. Only succeeds when the credential is an Operator (is_operator claim); a trusted system service credential is refused.

```
minerva-operator projects deletions skip [flags]
```

### Options

```
  -h, --help             help for skip
      --project string   Project ID (required)
      --reason string    why the task is skipped; goes to the audit log (required)
      --service string   service whose FAILED deletion task to skip (required)
  -y, --yes              skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects deletions](minerva-operator_projects_deletions.md)	 - Inspect and repair Project deletions (cleanup tasks per service)

