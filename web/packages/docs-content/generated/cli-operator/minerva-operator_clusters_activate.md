## minerva-operator clusters activate

Let a verified workload cluster receive new Projects

### Synopsis

Makes a STANDBY or DRAINING cluster ACTIVE. It needs a current acceptance check (see verify), and a cluster in project-admin's cluster list (default always counts). Only the state changes: nothing is applied or restarted. With automatic activation turned on (off by default), project-admin does the same for the oldest verified STANDBY cluster when the ACTIVE ones run short of room. Placement is fill-first in registration order, so activating an earlier cluster makes it take new Projects again. A Project placed on a cluster never moves. Only succeeds when the credential is an Operator (is_operator claim) or the cluster automation (a trusted system service in the service group cluster-automation). The change is audited.

```
minerva-operator clusters activate <cluster-id> [flags]
```

### Options

```
  -h, --help   help for activate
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

