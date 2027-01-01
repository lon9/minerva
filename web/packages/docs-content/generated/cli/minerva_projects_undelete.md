## minerva projects undelete

Cancel the pending deletion of a Project

### Synopsis

Restores a Project scheduled for deletion to ACTIVE. Fails once the grace period has ended and cleanup has started.

```
minerva projects undelete <project> [flags]
```

### Options

```
  -h, --help   help for undelete
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects](minerva_projects.md)	 - Manage Projects and Environments

