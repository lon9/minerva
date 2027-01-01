## minerva-operator notifications list

List your notifications, newest first

```
minerva-operator notifications list [flags]
```

### Options

```
  -h, --help                  help for list
      --limit int             maximum number of results (0 = unlimited)
      --min-severity string   only notifications at or above this severity: info, warning or error
      --unread-only           only notifications you have not read yet
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator notifications](minerva-operator_notifications.md)	 - Read, watch and send notifications as an Operator

