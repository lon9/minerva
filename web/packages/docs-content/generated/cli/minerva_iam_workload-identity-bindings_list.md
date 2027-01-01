## minerva iam workload-identity-bindings list

List the Workload Identity bindings of a ServiceAccount, or of the whole Project

```
minerva iam workload-identity-bindings list [flags]
```

### Options

```
  -h, --help                     help for list
      --project string           owning Project name or ID (default: the profile's default Project)
      --service-account string   ServiceAccount ID whose bindings to list (default: every binding in the Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam workload-identity-bindings](minerva_iam_workload-identity-bindings.md)	 - Manage Workload Identity bindings between Applications, Functions or Jobs and ServiceAccounts

