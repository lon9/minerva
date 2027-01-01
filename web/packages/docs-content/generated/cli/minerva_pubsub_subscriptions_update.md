## minerva pubsub subscriptions update

Change a Subscription's delivery settings

### Synopsis

Change a Subscription's delivery settings. Only the flags given are changed; 0 selects
the platform default. The Topic and the start position cannot be changed, and
delivery progress is kept.

```
minerva pubsub subscriptions update <name-or-id> [flags]
```

### Options

```
      --ack-wait duration   time before an unacknowledged message is redelivered, e.g. 30s (0 = platform default)
  -h, --help                help for update
      --max-deliver int32   maximum delivery attempts per message (0 = platform default)
      --project string      owning Project name or ID (default: the profile's default Project)
      --topic string        Topic (name or id) holding the Subscription; only needed to tell apart Subscriptions of the same name
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub subscriptions](minerva_pubsub_subscriptions.md)	 - Manage Subscriptions

