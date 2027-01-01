## minerva secrets create

Create an empty secret; add its value with `secrets versions add`

```
minerva secrets create <name> [flags]
```

### Options

```
      --description string   what the secret is for (never put the value here)
  -h, --help                 help for create
      --project string       owning Project name or ID (default: the profile's default Project)
      --task string          id of the Task that owns the secret and deletes it when it ends
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva secrets](minerva_secrets.md)	 - Manage secrets and their versions

