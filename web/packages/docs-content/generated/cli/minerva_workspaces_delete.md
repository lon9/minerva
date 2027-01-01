## minerva workspaces delete

Delete a workspace and its files

```
minerva workspaces delete <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for delete
      --project string       owning Project name or ID (default: the profile's default Project)
  -y, --yes                  skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva workspaces](minerva_workspaces.md)	 - Run commands in isolated, disposable containers

