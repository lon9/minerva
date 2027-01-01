## minerva pubsub subscriptions get

Show a Subscription

```
minerva pubsub subscriptions get <name-or-id> [flags]
```

### Options

```
  -h, --help             help for get
      --project string   owning Project name or ID (default: the profile's default Project)
      --topic string     Topic (name or id) holding the Subscription; only needed to tell apart Subscriptions of the same name
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub subscriptions](minerva_pubsub_subscriptions.md)	 - Manage Subscriptions

