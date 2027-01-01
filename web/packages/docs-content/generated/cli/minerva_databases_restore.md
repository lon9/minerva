## minerva databases restore

Create a new Database from another Database's backups (point-in-time recovery)

### Synopsis

Create a new Database seeded from the backups of <source-name-or-id>, which must be in the same Project.
A deleted Database, for 7 days, and one of another Environment are given by id.
The new Database runs the source's PostgreSQL major version and gets at least its storage. Without
--target-time it restores to the latest point; see `restore-points` for the window.

```
minerva databases restore <source-name-or-id> [flags]
```

### Options

```
      --deletion-protection     refuse deletion until cleared (default true; pass =false to allow delete) (default true)
      --display-name string     human-readable name (defaults to --name)
      --environment string      owning Environment name or ID (default: the profile's default Environment)
      --extension strings       PostgreSQL extension for the platform to enable (repeatable): vector (pgvector); it cannot be removed later
  -h, --help                    help for restore
      --high-availability       run three instances with one synchronous replica
      --name string             unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable
      --plan string             size: nano, small or medium (required)
      --project string          owning Project name or ID (default: the profile's default Project)
      --storage-gb int32        volume size in GB, up to the plan's cap (required)
      --target-time string      RFC 3339 point in time to recover to (default: the latest)
      --version string          PostgreSQL major version: 16, 17, 18 or 19 (default 17; a restore keeps the source's)
      --wait                    wait for the new Database to become available; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases](minerva_databases.md)	 - Manage managed PostgreSQL Databases, their credentials and backups

