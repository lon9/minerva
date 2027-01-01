## minerva-operator clusters verify

Run the acceptance checks of a joined cluster, and record a pass

### Synopsis

So far it checks that the cluster is registered as configured; its composition, read with kubeconfigFile once its issuer is the registered one (node architecture and readiness, required CRDs, components rolled out); and that every replica of every Platform service reaches it, as the Platform's Prometheus reports (the Platform kubeconfig must allow services/proxy in monitoring); and that the Platform and the other registered workload clusters, reached at the addresses in valuesDir's connection.yaml files, refuse a token for the cluster's audience: a 10 minute token of the Platform's default/default ServiceAccount, which has no rights in the cluster (it must allow creating serviceaccounts/token in default). With --probe-image it also checks isolation: it creates two test Environments in the cluster, marked with the label paas.dev/verify-run, runs cluster-verify-probe Pods under gVisor in them, tries that a Pod reaches its own Environment and DNS and not the other Environment, the Kubernetes API, the cloud metadata address or the kubelets, and removes them. It also checks that the cluster reaches the Platform, by completing TLS with each of its names and verifying the certificate: the workload entry point under the cluster's platform-ca ConfigMaps (it must allow getting them), from a Pod in a Namespace it makes, which has no tenant policy (it must allow creating, listing and deleting namespaces); and the public API, registry, S3 and tenant NATS names under publicly trusted roots, from a Pod in a test Environment. Routes, client certificates, tokens and requests are not tried. With the flag it also runs end to end: in another test Environment it creates a Build of the probe image as an existing image, a Release and a worker Application, waits for the Application to become ready, deletes it and sees its Deployment go. The cluster's build-controller must accept the image: its registry has to be one it allows, and the image pinned by digest or readable without credentials (it must allow creating builds, releases and applications, deleting applications, and getting deployments and listing pods). With the flag it also writes to a 1Gi claim of the default StorageClass, in a Namespace it makes (it must allow creating persistentvolumeclaims; a volume the class retains stays). With or without it, it connects from this machine to a name under the tenants' wildcard, *.<id>.apps.<domain>, on 443, which needs DNS, a publicly trusted certificate and any answer. With or without it, it checks monitoring: it sees Prometheus's Watchdog in the cluster's Alertmanager, sends one test alert, which reaches the cluster's Discord or Slack receiver, sees the receiver accept a notification and silences the alert (it must allow get and create on services/proxy in monitoring). Check that the message arrived. What an interrupted run left is removed first. Do not run two verifies against one cluster at a time. Without the flag it creates no Kubernetes object in the cluster. It also checks identity: IAM must accept a token of the cluster's default ServiceAccount, issued for an audience that only this check accepts (the kubeconfig must allow creating serviceaccounts/token in default). No Workload Identity binding is exchanged and no tenant image is pulled, which need a Project on the cluster: check both after activating it. Only when every check passes, which needs --probe-image, does it record the pass, with the connection fingerprint read before the checks, so that the cluster can be activated; otherwise it fails and records nothing. A change of the cluster's connection voids the record.

```
minerva-operator clusters verify -f <cluster config file> [flags]
```

### Options

```
      --audience-prefix string   prefix of the audience the cluster trusts, the charts' kubeClusters.tokenAudiencePrefix (default "minerva-workload-api")
  -f, --file string              cluster config file (required)
  -h, --help                     help for verify
      --probe-image string       cluster-verify-probe image the cluster's nodes can pull; without it the checks that run Pods are skipped
      --wait duration            how long each check waits, such as for the components to be ready or the Platform's services to reach the cluster (default 3m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

