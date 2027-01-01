## minerva-operator clusters join

Connect a cluster to the installation

### Synopsis

Changes the cluster, the Platform's cluster and the values directory, and over SSH the nodes of a k3s cluster. First it checks, changing nothing, that preflight passes, that the values directory has base/ and shared/ and holds every other registered cluster, and that it agrees about the Platform. Then: the cluster's prerequisites (cert-manager, DNS-01 issuers with a Cloudflare token, the tenant wildcard certificate, Secrets, Knative), network admission, the mTLS client certificate, and the workload helmfile. For distribution k3s it configures the nodes after the prerequisites, servers first: the apiservers trust the Platform's tokens, and every node gets registry-credential-provider (credentialProviderFile) and, with secrets.registryPullToken, the credential of the private registry. A node restarts k3s only when its files change. That the cluster accepts the Platform's tokens is checked once the network is open. Before changing anything it refuses a node it cannot reach, settings it would collide with and files it did not write. For distribution existing, all of this is yours to set up. Then it registers the cluster as STANDBY: it writes platform/generated, applies the Secrets kube-clusters and the ConfigMap cluster-ca, applies only the releases of the Platform's helmfile that hold the clusters (project-admin, iam-admin and those with kubeClusters), and rolls them. It first checks that no live connection would change. The checkout and the values directory must hold those releases as installed. Then it creates or finds the cluster's four trusted ServiceAccounts, stores their client secrets in the cluster and their client ids in <id>/bootstrap, registers them, and applies the workload helmfile again. A client secret is rotated only when none can be recovered. Registering gives authority, so that step needs a human Operator: other callers pass it only after one has run it. A dedicated Tenant NATS cluster (platform.nats) is made to admit the cluster's nodes, with platform.nats.kubeconfigFile. Last, it updates the clusters joined before, whose tenants' egress limits cover the new cluster's addresses: give each one's config file with --connected-config. Only its id, arch, domain, distribution, kubeconfigFile, apiServerURL, publicAddresses and valuesDir are read and checked, so the rest may be left out. It writes their generated values and applies their orchestrator release only. Where the Platform's cluster runs workloads too, its orchestrator is updated as well, with the single-cluster helmfile and the platform layers, and IAM Admin keeps trusting that cluster's CA. Before anything is changed it renders each orchestrator with helmfile template and refuses unless the egress limits alone differ from what runs, and no running limit is lifted. The cluster is left STANDBY. Running it again applies the same things again.

```
minerva-operator clusters join -f <cluster config file> [flags]
```

### Options

```
      --audience-prefix string         prefix of the audience the cluster trusts, the charts' kubeClusters.tokenAudiencePrefix (default "minerva-workload-api")
      --connected-config stringArray   cluster config file of a cluster joined before, of which only what join uses is read; repeat it for every one
      --default-runs-workloads         whether the Platform's own cluster also runs workloads; required while there is no platform/connection.yaml
  -f, --file string                    cluster config file (required)
  -h, --help                           help for join
      --network-admitted               with networkAdmission.mode manual: the connections are already allowed, so do not ask
      --repo string                    checkout of the minerva repository: charts, helmfile and manifests (default ".")
      --reserve-cluster-ids strings    IDs of clusters not joined yet, to list with the joined ones in kubeClusters.tokenClusterIDs so that joining one does not change the Pods' definition; give the same IDs on every join and remove
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

