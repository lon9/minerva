## minerva-operator projects deletions retry

Re-run one FAILED Project deletion task

### Synopsis

Puts a FAILED cleanup task back to PENDING with its attempts reset, so the service retries the cleanup. Fails with FAILED_PRECONDITION for any other state. Only succeeds when the credential is an Operator (is_operator claim); a trusted system service credential is refused.

```
minerva-operator projects deletions retry [flags]
```

### Options

```
  -h, --help             help for retry
      --project string   Project ID (required)
      --service string   service whose FAILED deletion task to retry (required)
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

