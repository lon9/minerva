## minerva git-credentials delete

Delete a Git credential and its stored secret

### Synopsis

Delete a Git credential. It is refused while an Application's auto-build or a retained Build still refers to it.

```
minerva git-credentials delete <id> [flags]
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

* [minerva git-credentials](minerva_git-credentials.md)	 - Register and manage Git credentials for cloning private repositories

