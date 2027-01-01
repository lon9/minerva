## minerva pubsub topics delete

Delete a Topic, its Subscriptions and its retained messages

```
minerva pubsub topics delete <name-or-id> [flags]
```

### Options

```
  -h, --help                    help for delete
      --project string          owning Project name or ID (default: the profile's default Project)
      --wait                    wait for the Topic to be gone; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
  -y, --yes                     skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub topics](minerva_pubsub_topics.md)	 - Manage Topics

