## minerva databases update

Change a Database's display name, version, plan, storage, HA, deletion protection or extensions

### Synopsis

Change only the settings whose flags are given. Storage can only grow, the version can only go up (a major
upgrade needs a successful backup first) and the plan must allow the storage. Use `stop` and `start` to hibernate.

```
minerva databases update <name-or-id> [flags]
```

### Options

```
      --deletion-protection   refuse deletion until cleared (default true)
      --display-name string   new display name (the name cannot be changed)
      --environment string    owning Environment name or ID (default: the profile's default Environment)
      --extension strings     PostgreSQL extensions for the platform to enable, as the full list (repeatable): vector (pgvector); an enabled one cannot be removed
  -h, --help                  help for update
      --high-availability     run three instances with one synchronous replica
      --plan string           new plan: nano, small or medium
      --project string        owning Project name or ID (default: the profile's default Project)
      --storage-gb int32      new volume size in GB (can only grow)
      --version string        PostgreSQL major version to upgrade to
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases](minerva_databases.md)	 - Manage managed PostgreSQL Databases, their credentials and backups

