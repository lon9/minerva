## minerva buckets credentials

Issue temporary S3 credentials limited to a Bucket

### Synopsis

Issues temporary S3 credentials (AWS STS form) limited to the Bucket and the requested accesses.
By default the credentials are printed as shell exports (use with eval); -o json|yaml prints them structured.

```
minerva buckets credentials <name> [flags]
```

### Options

```
      --access strings   accesses to grant: read, write, delete (comma-separated) (default [read])
  -h, --help             help for credentials
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva buckets](minerva_buckets.md)	 - Create and manage object storage Buckets

