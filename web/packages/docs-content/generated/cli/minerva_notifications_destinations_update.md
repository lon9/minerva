## minerva notifications destinations update

Change a destination

### Synopsis

Change a destination. Only the flags given are changed. --enable also clears the
disabled reason and the failure count of a destination that was switched off
after repeated delivery failures; replace a dead webhook with --webhook-url-file first.

```
minerva notifications destinations update <name-or-id> [flags]
```

### Options

```
      --clear-event-type-prefixes       send every event type again
      --disable                         switch the destination off
      --enable                          switch the destination on
      --event-type-prefix stringArray   replace the event type filter with these prefixes (repeatable)
  -h, --help                            help for update
      --min-severity string             lowest severity to send: info, warning or error
      --name string                     new name
      --project string                  owning Project name or ID (default: the profile's default Project)
      --webhook-url-file string         file holding the replacement webhook URL, or - for stdin
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva notifications destinations](minerva_notifications_destinations.md)	 - Send a Project's notifications to Slack or Discord

