## minerva pubsub subscriptions list

List a Project's Subscriptions

```
minerva pubsub subscriptions list [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --project string   owning Project name or ID (default: the profile's default Project)
      --topic string     only Subscriptions of this Topic (name or id)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub subscriptions](minerva_pubsub_subscriptions.md)	 - Manage Subscriptions

