## minerva pubsub subscriptions create

Create a Subscription on a Topic

```
minerva pubsub subscriptions create <name> [flags]
```

### Options

```
      --ack-wait duration       time before an unacknowledged message is redelivered, e.g. 30s (0 = platform default)
  -h, --help                    help for create
      --max-deliver int32       maximum delivery attempts per message (0 = platform default)
      --project string          owning Project name or ID (default: the profile's default Project)
      --start-from string       where delivery starts: all (retained messages too, default) or new
      --task string             id of the Task that owns the Subscription and deletes it when it ends
      --topic string            ACTIVE Topic (name or id) to subscribe to (required)
      --wait                    wait for the Subscription to be ready; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub subscriptions](minerva_pubsub_subscriptions.md)	 - Manage Subscriptions

