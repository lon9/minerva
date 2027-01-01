## minerva audit retention update

Update a Project's retention policy

```
minerva audit retention update [flags]
```

### Options

```
      --archive-bucket string            Storage Bucket that receives the archive; required when enabling, locked while enabled (omit to keep the stored one)
      --archive-enabled                  enable archival to a Storage Bucket in the Project (needs --archive-bucket)
      --confirm-archive-disable string   must equal --project; required when disabling archival (archive-enabled true -> false)
  -h, --help                             help for update
      --project string                   owning Project name or ID (default: the profile's default Project)
      --retention-class string           retention class for new events: 30d, 90d, or 365d (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva audit retention](minerva_audit_retention.md)	 - Manage a Project's audit log retention policy

