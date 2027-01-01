## minerva databases backups create

Start a base backup now, in addition to the daily one

```
minerva databases backups create <name-or-id> [flags]
```

### Options

```
      --environment string      owning Environment name or ID (default: the profile's default Environment)
  -h, --help                    help for create
      --project string          owning Project name or ID (default: the profile's default Project)
      --wait                    wait for the backup to finish; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases backups](minerva_databases_backups.md)	 - List and trigger a Database's base backups

