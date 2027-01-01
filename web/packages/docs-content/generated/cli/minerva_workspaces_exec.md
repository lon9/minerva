## minerva workspaces exec

Run a command in a workspace

### Synopsis

Run one command in a workspace and print its output. The command is killed after --timeout; start
longer work is started in the background and followed when --timeout is over 45s. The command line is recorded in the audit
log, so pass secrets in a file (`minerva workspaces write`) and not as arguments.

```
minerva workspaces exec <name-or-id> -- <command> [args...] [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for exec
      --project string       owning Project name or ID (default: the profile's default Project)
      --timeout duration     time limit: 1s to 45s (default 30s) runs in one call; longer, up to 2h, runs in the background and is followed until it ends
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva workspaces](minerva_workspaces.md)	 - Run commands in isolated, disposable containers

