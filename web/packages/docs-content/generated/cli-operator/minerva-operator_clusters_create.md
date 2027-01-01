## minerva-operator clusters create

Set up k3s, Cilium and gVisor on a new machine over SSH

### Synopsis

For distribution k3s with one server node. Over SSH it writes k3s' config, the gvisor RuntimeClass and the Cilium chart, installs gVisor and k3s at the versions the dev cluster and the Vultr test environment use, waits for the node to be Ready, and writes the administrator's kubeconfig to kubeconfigFile with apiServerURL as its server, mode 0600. The machine must be a Debian or Ubuntu of the cluster's arch, with SSH and passwordless sudo, and its host key known to ssh. Only id, arch, domain, distribution, nodes, kubeconfigFile and apiServerURL are read; join's settings may be added later. Before changing anything it refuses a node that has settings of yours (files it would overwrite, or k3s running without its files) and a kubeconfigFile that is already there while the node is not set up. Running it again finishes what stopped and changes nothing that is done.

```
minerva-operator clusters create -f <cluster config file> [flags]
```

### Options

```
  -f, --file string   cluster config file (required)
  -h, --help          help for create
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters

