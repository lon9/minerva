## minerva databases create

Create a Database (provisioning continues in the background)

```
minerva databases create [flags]
```

### Options

```
      --deletion-protection     refuse deletion until cleared (default true; pass =false to allow delete) (default true)
      --display-name string     human-readable name (defaults to --name)
      --environment string      owning Environment name or ID (default: the profile's default Environment)
      --extension strings       PostgreSQL extension for the platform to enable (repeatable): vector (pgvector); it cannot be removed later
  -h, --help                    help for create
      --high-availability       run three instances with one synchronous replica
      --name string             unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable
      --plan string             size: nano, small or medium (required)
      --project string          owning Project name or ID (default: the profile's default Project)
      --storage-gb int32        volume size in GB, up to the plan's cap (required)
      --version string          PostgreSQL major version: 16, 17, 18 or 19 (default 17; a restore keeps the source's)
      --wait                    wait for the Database to become available; exits non-zero if it fails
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

