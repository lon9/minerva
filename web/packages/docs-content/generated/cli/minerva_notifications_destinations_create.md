## minerva notifications destinations create

Register a Slack or Discord destination

### Synopsis

Register a Slack or Discord incoming-webhook destination for the Project's notifications.
The webhook URL is a secret: it is read from --webhook-url-file (- for stdin), is never
shown again, and is not checked on registration; run `destinations test` to verify it.

```
minerva notifications destinations create <name> [flags]
```

### Options

```
      --channel string                  slack or discord
      --event-type-prefix stringArray   only send events whose type starts with this (repeatable; default: all)
  -h, --help                            help for create
      --min-severity string             lowest severity to send: info, warning or error (default "info")
      --project string                  owning Project name or ID (default: the profile's default Project)
      --webhook-url-file string         file holding the incoming-webhook URL, or - to read it from stdin
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva notifications destinations](minerva_notifications_destinations.md)	 - Send a Project's notifications to Slack or Discord

