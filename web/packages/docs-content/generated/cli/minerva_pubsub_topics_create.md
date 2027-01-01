## minerva pubsub topics create

Create a Topic

```
minerva pubsub topics create <name> [flags]
```

### Options

```
  -h, --help                    help for create
      --max-bytes int           total bytes the Topic may retain (0 = platform default)
      --max-msg-bytes int       largest accepted message in bytes (0 = platform default)
      --project string          owning Project name or ID (default: the profile's default Project)
      --retention duration      how long messages are kept, e.g. 24h (0 = platform default)
      --task string             id of the Task that owns the Topic and deletes it when it ends
      --wait                    wait for the Topic to be ready; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub topics](minerva_pubsub_topics.md)	 - Manage Topics

