## minerva-operator functions list

List Functions across every Project and workload cluster

### Synopsis

Lists Functions of every Project on every workload cluster, ordered by cluster, Environment and Function ID. An unreachable cluster is an error, never a shorter list.

```
minerva-operator functions list [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --project string   only this Project's Functions
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator functions](minerva-operator_functions.md)	 - Inspect Functions across every Project (read-only)

