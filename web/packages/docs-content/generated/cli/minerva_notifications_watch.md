## minerva notifications watch

Stream notifications as they arrive

### Synopsis

Streams notifications as they arrive. The server ends the stream when the access token expires
(at least every 10 minutes) and it is opened again; one that arrives in between is not printed,
so use `notifications list` when none may be missed.

```
minerva notifications watch [flags]
```

### Options

```
  -h, --help   help for watch
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva notifications](minerva_notifications.md)	 - List, watch, and manage your notifications

