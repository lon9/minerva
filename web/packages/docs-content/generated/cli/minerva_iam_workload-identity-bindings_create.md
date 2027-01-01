## minerva iam workload-identity-bindings create

Let an Application, Function or Job act as a ServiceAccount

```
minerva iam workload-identity-bindings create [flags]
```

### Options

```
      --application string       Application ID to bind (exactly one of --application, --function and --job)
      --environment string       owning Environment name or ID (default: the profile's default Environment)
      --function string          Function ID to bind (exactly one of --application, --function and --job)
  -h, --help                     help for create
      --job string               Job ID to bind (exactly one of --application, --function and --job)
      --project string           owning Project name or ID (default: the profile's default Project)
      --service-account string   ServiceAccount ID the workload will act as (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam workload-identity-bindings](minerva_iam_workload-identity-bindings.md)	 - Manage Workload Identity bindings between Applications, Functions or Jobs and ServiceAccounts

