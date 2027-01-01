## minerva buckets

Create and manage object storage Buckets

### Options

```
  -h, --help   help for buckets
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva buckets create](minerva_buckets_create.md)	 - Create a Bucket
* [minerva buckets credentials](minerva_buckets_credentials.md)	 - Issue temporary S3 credentials limited to a Bucket
* [minerva buckets delete](minerva_buckets_delete.md)	 - Request deletion of a Bucket (purged after a grace period unless restored)
* [minerva buckets get](minerva_buckets_get.md)	 - Get a Bucket
* [minerva buckets list](minerva_buckets_list.md)	 - List the Buckets in a Project
* [minerva buckets objects](minerva_buckets_objects.md)	 - Read and write small objects (at most 256 KiB) without an S3 client
* [minerva buckets restore](minerva_buckets_restore.md)	 - Cancel a pending Bucket deletion

