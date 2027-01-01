## minerva repositories delete

Permanently delete every tag of a repository

```
minerva repositories delete <repository> [flags]
```

### Options

```
  -h, --help             help for delete
      --project string   owning Project name or ID (default: the profile's default Project)
  -y, --yes              skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva repositories](minerva_repositories.md)	 - Inspect and delete container image repositories and tags

