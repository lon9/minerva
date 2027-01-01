## minerva volumes update

Change a Volume's display name, size or deletion protection

### Synopsis

Change only the settings whose flags are given. The size can only grow, and only where the platform's storage supports expansion. The name cannot be changed.

```
minerva volumes update <name-or-id> [flags]
```

### Options

```
      --deletion-protection   refuse deletion until cleared (default true)
      --display-name string   new display name
      --environment string    owning Environment name or ID (default: the profile's default Environment)
  -h, --help                  help for update
      --project string        owning Project name or ID (default: the profile's default Project)
      --size-gb int32         new capacity in GiB (can only grow)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva volumes](minerva_volumes.md)	 - Manage persistent Volumes that Applications and Jobs mount

