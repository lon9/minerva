## minerva pubsub subscriptions delete

Delete a Subscription

```
minerva pubsub subscriptions delete <name-or-id> [flags]
```

### Options

```
  -h, --help                    help for delete
      --project string          owning Project name or ID (default: the profile's default Project)
      --topic string            Topic (name or id) holding the Subscription; only needed to tell apart Subscriptions of the same name
      --wait                    wait for the Subscription to be gone; exits non-zero if it fails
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

* [minerva pubsub subscriptions](minerva_pubsub_subscriptions.md)	 - Manage Subscriptions

