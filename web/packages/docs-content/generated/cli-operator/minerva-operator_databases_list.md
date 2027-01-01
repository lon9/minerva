## minerva-operator databases list

List Databases across every Project and workload cluster

### Synopsis

Lists Databases of every Project on every workload cluster, for capacity and abuse review. An unreachable cluster is an error, never a shorter list.

```
minerva-operator databases list [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --project string   only this Project's Databases
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator databases](minerva-operator_databases.md)	 - Inspect and stop Databases across every Project

