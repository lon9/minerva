## minerva pubsub messages peek

Show retained messages of a Topic without consuming them

### Synopsis

Reads retained messages without touching any Subscription's delivery state.
With --subscription (and no --from-sequence) it starts after what that Subscription has acknowledged.

```
minerva pubsub messages peek <name-or-id> [flags]
```

### Options

```
      --from-sequence uint    first stream sequence to read (0 = oldest retained, or the Subscription's pending position)
  -h, --help                  help for peek
      --limit int32           maximum messages (0 = server default, at most 100)
      --project string        owning Project name or ID (default: the profile's default Project)
      --subscription string   show what this Subscription has not acknowledged yet
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub messages](minerva_pubsub_messages.md)	 - Publish a test message to a Topic or peek at its retained messages

