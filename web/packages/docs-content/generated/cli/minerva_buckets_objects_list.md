## minerva buckets objects list

List the objects of a Bucket

```
minerva buckets objects list <bucket> [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --prefix string    only keys starting with this
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva buckets objects](minerva_buckets_objects.md)	 - Read and write small objects (at most 256 KiB) without an S3 client

