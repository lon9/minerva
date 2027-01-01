## minerva notifications destinations test

Send one test message to a destination

### Synopsis

Send one test message and report what the destination answered. Exits non-zero when it was not delivered.

```
minerva notifications destinations test <name-or-id> [flags]
```

### Options

```
  -h, --help             help for test
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva notifications destinations](minerva_notifications_destinations.md)	 - Send a Project's notifications to Slack or Discord

