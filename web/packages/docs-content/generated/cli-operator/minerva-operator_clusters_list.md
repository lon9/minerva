## minerva-operator clusters list

List registered workload clusters in registration order (read-only)

### Synopsis

Shows each cluster's id, state (STANDBY, ACTIVE or DRAINING), whether its acceptance check is current, reserved units and Functions with their placement and capacity lines, OIDC issuer and API server URL. Contains no credentials. -o json also shows the connection_fingerprint record-verification needs.

```
minerva-operator clusters list [flags]
```

### Options

```
  -h, --help   help for list
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

