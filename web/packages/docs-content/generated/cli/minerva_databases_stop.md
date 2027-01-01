## minerva databases stop

Hibernate a Database: Pods are removed, volumes and data stay

```
minerva databases stop <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for stop
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases](minerva_databases.md)	 - Manage managed PostgreSQL Databases, their credentials and backups

