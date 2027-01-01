## minerva secrets list

List the Project's secrets

```
minerva secrets list [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --project string   owning Project name or ID (default: the profile's default Project)
      --show-deleted     include deleted secrets that can still be restored
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva secrets](minerva_secrets.md)	 - Manage secrets and their versions

