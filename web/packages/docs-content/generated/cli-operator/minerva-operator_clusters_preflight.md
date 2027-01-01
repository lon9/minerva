## minerva-operator clusters preflight

Check that a cluster or its machines are ready to be joined (read-only)

### Synopsis

Reads the cluster config file and checks, without changing anything, what must hold before create and join. For distribution existing: the nodes, the gvisor RuntimeClass, Cilium, a default StorageClass, an issuer of its own, and that the cluster accepts the Platform's tokens for its own audience (it asks the Platform for a short-lived token). For distribution k3s: the same of the cluster, except its trust of the Platform, which join configures; and SSH, passwordless sudo and the architecture of each node, whose host keys must already be known to ssh. Every check is printed, and the command fails if any of them failed.

```
minerva-operator clusters preflight -f <cluster config file> [flags]
```

### Options

```
      --audience-prefix string   prefix of the audience the cluster trusts, the charts' kubeClusters.tokenAudiencePrefix (default "minerva-workload-api")
  -f, --file string              cluster config file (required)
  -h, --help                     help for preflight
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

