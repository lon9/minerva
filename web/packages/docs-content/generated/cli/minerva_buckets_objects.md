## minerva buckets objects

Read and write small objects (at most 256 KiB) without an S3 client

### Synopsis

Reads and writes small objects (at most 256 KiB) through the API.
For larger objects, or to delete, use `minerva buckets credentials` with an S3 client.

### Options

```
  -h, --help   help for objects
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva buckets](minerva_buckets.md)	 - Create and manage object storage Buckets
* [minerva buckets objects get](minerva_buckets_objects_get.md)	 - Write an object's content to standard output or a file
* [minerva buckets objects list](minerva_buckets_objects_list.md)	 - List the objects of a Bucket
* [minerva buckets objects put](minerva_buckets_objects_put.md)	 - Write a file, or standard input, to an object

