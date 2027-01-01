## minerva iam service-accounts create

Create a ServiceAccount

```
minerva iam service-accounts create [flags]
```

### Options

```
  -h, --help                    help for create
      --name string             ServiceAccount name (required)
      --no-client-credentials   do not issue a static client_id/client_secret (the ServiceAccount then authenticates only through a workload identity binding)
      --project string          owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam service-accounts](minerva_iam_service-accounts.md)	 - Manage IAM ServiceAccounts

