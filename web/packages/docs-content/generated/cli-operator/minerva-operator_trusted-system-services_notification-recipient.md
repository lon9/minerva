## minerva-operator trusted-system-services notification-recipient

Deliver OPERATOR-scope notifications to a trusted ServiceAccount (ADR-0126)

### Synopsis

Deliver OPERATOR-scope notifications to a trusted ServiceAccount, so an event-driven
automation running as that ServiceAccount receives the same events a human Operator does
(read them with its own credentials via WatchNotifications). Use --disable to stop.

```
minerva-operator trusted-system-services notification-recipient [flags]
```

### Options

```
      --disable                  stop delivering OPERATOR-scope notifications
  -h, --help                     help for notification-recipient
      --service-account string   trusted ServiceAccount ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator trusted-system-services](minerva-operator_trusted-system-services.md)	 - Manage the trusted internal system service registry (ADR-0025)

