## minerva-operator clusters record-connection

Write a registered cluster's connection to the values directory, applying nothing

### Synopsis

For a cluster that was registered without join, or whose apiserver CA changed. Writes <valuesDir>/<id>/connection.yaml (the registered API server URL, the CA, the public addresses, the tenant domain and the distribution), replacing it, and <valuesDir>/platform/connection.yaml if there is none. Nothing is applied to any cluster or to the Platform. The CA comes from kubeconfigFile, after checking that its cluster has the registered issuer, which no other cluster may share; with --ca-file it comes from that file and is not checked against the cluster. A config file that differs from an existing platform/connection.yaml is refused: change the Platform in that file.

```
minerva-operator clusters record-connection -f <cluster config file> [flags]
```

### Options

```
      --ca-file string           PEM of the apiserver's CA, instead of the one in kubeconfigFile
      --default-runs-workloads   whether the Platform's own cluster also runs workloads; required while there is no platform/connection.yaml
  -f, --file string              cluster config file (required)
  -h, --help                     help for record-connection
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

