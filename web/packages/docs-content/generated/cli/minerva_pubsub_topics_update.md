## minerva pubsub topics update

Change a Topic's limits

### Synopsis

Change a Topic's limits. Only the flags given are changed; 0 selects the platform default.
Retained messages are kept, but lowering --retention or --max-bytes discards the
messages beyond the new limit once the Stream is reconciled.

```
minerva pubsub topics update <name-or-id> [flags]
```

### Options

```
  -h, --help                 help for update
      --max-bytes int        total bytes the Topic may retain (0 = platform default)
      --max-msg-bytes int    largest accepted message in bytes (0 = platform default)
      --project string       owning Project name or ID (default: the profile's default Project)
      --retention duration   how long messages are kept, e.g. 24h (0 = platform default)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub topics](minerva_pubsub_topics.md)	 - Manage Topics

