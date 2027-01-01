## minerva-operator clusters remove

Take a cluster that never took a Project out of the installation

### Synopsis

For a cluster whose first join failed and will not be run again, or a spare that is no longer wanted: while it is registered, join and verify of other clusters need it. Only a STANDBY cluster, or one that was never registered but that the values directory has, can be removed. The cluster itself is not touched and need not exist. If its connection.yaml has public addresses, the other orchestrators limit what their tenants reach on them (as join set them): give the config file of every other joined cluster with --connected-config, as for join, and their orchestrators, with that of "default" where it runs workloads, are applied last with the limits of the clusters that stay. A dedicated Tenant NATS cluster stops admitting the addresses (--nats-kubeconfig). Their tenants then reach every port of the removed addresses that those clusters do not also have, so destroy those machines or keep them closed to the other clusters. First it checks, changing nothing, that the caller is a human Operator, that the values directory holds every other registered cluster, and that no other connection of the Platform would change. Then: it applies project-admin alone without the cluster, which from then on cannot become ACTIVE; takes its connection from the Secrets kube-clusters and the ConfigMap cluster-ca and applies the other releases that hold the clusters; removes it from the registry; revokes the trust in the four ServiceAccounts join made for it (the accounts and their Hydra clients stay); deletes its client Certificate and Secret on the Platform (a copy the cluster holds stays valid until it expires); updates those orchestrators; and deletes <id>/connection.yaml and <id>/generated from the values directory. The checkout and the values directory must hold the Platform's releases as installed. Running it again finishes a run that stopped. Only succeeds when the credential is an Operator (is_operator claim); a trusted system service credential is refused. The change is audited.

```
minerva-operator clusters remove <cluster-id> --values-dir <dir> --platform-kubeconfig <file> [flags]
```

### Options

```
      --audience-prefix string         the charts' kubeClusters.tokenAudiencePrefix (default "minerva-workload-api")
      --connected-config stringArray   with public addresses to remove: cluster config file of another joined cluster; repeat it for every one
  -h, --help                           help for remove
      --nats-kubeconfig string         kubeconfig of the dedicated Tenant NATS cluster, needed where there is one and the removed cluster has public addresses
      --platform-kubeconfig string     kubeconfig of the Platform's cluster (required)
      --repo string                    checkout of the minerva repository: charts, helmfile and manifests (default ".")
      --reserve-cluster-ids strings    IDs of clusters not joined yet, to list with the joined ones in kubeClusters.tokenClusterIDs so that joining one does not change the Pods' definition; give the same IDs on every join and remove
      --values-dir string              the shared values directory of all clusters (required)
  -y, --yes                            skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

