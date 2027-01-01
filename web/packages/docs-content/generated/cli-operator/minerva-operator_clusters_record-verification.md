## minerva-operator clusters record-verification

Record that a workload cluster passed its acceptance check

### Synopsis

Records a check you ran: the Platform does not run or repeat it, and the record allows the cluster to become ACTIVE. Read the cluster's connection_fingerprint (`clusters list -o json`) before the checks and pass it as --fingerprint; the record is refused if the connection settings changed since, and stops counting when they change later. Only succeeds when the credential is an Operator (is_operator claim) or the cluster automation (a trusted system service in the service group cluster-automation). The change is audited.

```
minerva-operator clusters record-verification <cluster-id> [flags]
```

### Options

```
      --fingerprint string   connection_fingerprint of the cluster when the checks ran (required)
  -h, --help                 help for record-verification
  -y, --yes                  skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

