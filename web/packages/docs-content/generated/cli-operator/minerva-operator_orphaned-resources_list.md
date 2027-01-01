## minerva-operator orphaned-resources list

List orphaned CRDs across every workload cluster (read-only; never deletes)

### Synopsis

Runs the orphan check now (it lists every workload cluster, so it can take a while) and prints the CRDs whose Project or Environment no longer exists or is deleted in Project Service. Per-kind totals and a notice when the list was cut off go to stderr, so -o json/yaml output stays parseable. A failed check is an error, never an empty list.

```
minerva-operator orphaned-resources list [flags]
```

### Options

```
  -h, --help          help for list
      --kind string   only list this kind (Environment, Application, Build, Release, ConfigRevision, Job); filters the server's capped list, so see the totals on stderr for the full count
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator orphaned-resources](minerva-operator_orphaned-resources.md)	 - Inspect Application Service CRDs whose Project or Environment is gone (ADR-0082)

