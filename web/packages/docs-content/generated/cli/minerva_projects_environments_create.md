## minerva projects environments create

Create an Environment

```
minerva projects environments create [flags]
```

### Options

```
  -h, --help                    help for create
      --name string             Environment name (required)
      --project string          owning Project name or ID (default: the profile's default Project)
      --task string             id of the Task that owns the Environment and deletes it when it ends
      --wait                    wait for the Environment to be provisioned (it stays in progress until its first workload); exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects environments](minerva_projects_environments.md)	 - Manage Environments

