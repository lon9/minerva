## minerva-operator clusters set-state

Change whether a workload cluster receives new Projects

### Synopsis

ACTIVE clusters receive new Projects; DRAINING ones keep theirs but get no new ones; STANDBY is a spare that never had any. Allowed changes: STANDBY to ACTIVE or DRAINING, ACTIVE to DRAINING, DRAINING to ACTIVE; asking for the current state does nothing. Becoming ACTIVE needs a current acceptance check (see record-verification), and the cluster must be in project-admin's cluster list (default always counts). A Project placed on a cluster never moves. Only succeeds when the credential is an Operator (is_operator claim) or the cluster automation (a trusted system service in the service group cluster-automation). The change is audited.

```
minerva-operator clusters set-state <cluster-id> <STANDBY|ACTIVE|DRAINING> [flags]
```

### Options

```
  -h, --help   help for set-state
  -y, --yes    skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

