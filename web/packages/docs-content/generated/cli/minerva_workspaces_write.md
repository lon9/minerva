## minerva workspaces write

Write a file into a workspace (from --file or standard input)

```
minerva workspaces write <name-or-id> <path> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
      --file string          local file to send (default: standard input)
  -h, --help                 help for write
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva workspaces](minerva_workspaces.md)	 - Run commands in isolated, disposable containers

