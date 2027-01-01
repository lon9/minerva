## minerva databases backups list

List a Database's backups, scheduled and manual

```
minerva databases backups list <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for list
      --limit int            maximum number of results (0 = unlimited)
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases backups](minerva_databases_backups.md)	 - List and trigger a Database's base backups

