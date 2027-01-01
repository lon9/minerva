## minerva buckets objects get

Write an object's content to standard output or a file

```
minerva buckets objects get <bucket> <key> [flags]
```

### Options

```
      --file string      write to this file instead of standard output
  -h, --help             help for get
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

