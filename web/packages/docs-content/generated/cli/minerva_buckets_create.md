## minerva buckets create

Create a Bucket

```
minerva buckets create [flags]
```

### Options

```
      --environment string      Environment that uses the bucket (informational only) (name or ID)
  -h, --help                    help for create
      --name string             Bucket name: a DNS-1123 label of at most 63 characters (required)
      --project string          owning Project name or ID (default: the profile's default Project)
      --task string             id of the Task that owns the bucket and deletes it when it ends
      --wait                    wait for the Bucket to be ready; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva buckets](minerva_buckets.md)	 - Create and manage object storage Buckets

