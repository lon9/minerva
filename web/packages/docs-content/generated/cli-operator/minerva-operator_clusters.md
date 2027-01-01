## minerva-operator clusters

Inspect and manage the registered workload clusters

### Options

```
  -h, --help   help for clusters
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator](minerva-operator.md)	 - minerva-operator is the CLI for minerva Platform Operators
* [minerva-operator clusters activate](minerva-operator_clusters_activate.md)	 - Let a verified workload cluster receive new Projects
* [minerva-operator clusters create](minerva-operator_clusters_create.md)	 - Set up k3s, Cilium and gVisor on a new machine over SSH
* [minerva-operator clusters join](minerva-operator_clusters_join.md)	 - Connect a cluster to the installation
* [minerva-operator clusters list](minerva-operator_clusters_list.md)	 - List registered workload clusters in registration order (read-only)
* [minerva-operator clusters preflight](minerva-operator_clusters_preflight.md)	 - Check that a cluster or its machines are ready to be joined (read-only)
* [minerva-operator clusters record-connection](minerva-operator_clusters_record-connection.md)	 - Write a registered cluster's connection to the values directory, applying nothing
* [minerva-operator clusters record-verification](minerva-operator_clusters_record-verification.md)	 - Record that a workload cluster passed its acceptance check
* [minerva-operator clusters remove](minerva-operator_clusters_remove.md)	 - Take a cluster that never took a Project out of the installation
* [minerva-operator clusters set-limits](minerva-operator_clusters_set-limits.md)	 - Change a workload cluster's placement and capacity lines
* [minerva-operator clusters set-state](minerva-operator_clusters_set-state.md)	 - Change whether a workload cluster receives new Projects
* [minerva-operator clusters verify](minerva-operator_clusters_verify.md)	 - Run the acceptance checks of a joined cluster, and record a pass

