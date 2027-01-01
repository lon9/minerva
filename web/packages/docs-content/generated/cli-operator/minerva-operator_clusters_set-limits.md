## minerva-operator clusters set-limits

Change a workload cluster's placement and capacity lines

### Synopsis

Changes only the lines given as flags. At a placement line no new Project is placed on the cluster; a reservation past a capacity line is refused, so a capacity line below what is reserved stops existing Projects from growing. A placement line must not exceed its capacity line. Check that the cluster really has room before raising a line: Projects cannot be moved. Only succeeds when the credential is an Operator (is_operator claim); a trusted system service credential is refused. The change is audited.

```
minerva-operator clusters set-limits <cluster-id> [flags]
```

### Options

```
      --capacity-units int32       units past which reservations are refused
      --function-capacity int32    Functions past which Function reservations are refused
      --function-placement int32   Functions at which no new Project is placed
  -h, --help                       help for set-limits
      --placement-units int32      units at which no new Project is placed
  -y, --yes                        skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

