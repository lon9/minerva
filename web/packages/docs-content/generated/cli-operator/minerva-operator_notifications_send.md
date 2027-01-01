## minerva-operator notifications send

Send a notification to a chosen audience

### Synopsis

Sends a notification exactly like an event from any other service; it cannot be recalled. --scope selects the audience: principal (needs --principal), project (needs --project), global or operator.

```
minerva-operator notifications send [flags]
```

### Options

```
  -h, --help               help for send
      --message string     short display text, at most 128 bytes (required)
      --principal string   principal to notify (required for --scope principal)
      --project string     Project to notify (required for --scope project)
      --scope string       audience: principal, project, global or operator (required)
      --severity string    info, warning or error (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator notifications](minerva-operator_notifications.md)	 - Read, watch and send notifications as an Operator

