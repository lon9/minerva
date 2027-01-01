## minerva pubsub messages publish

Publish one test message to a Topic (production publishers use a PUBLISHER credential)

```
minerva pubsub messages publish <name-or-id> [flags]
```

### Options

```
      --data string          message payload
      --file string          read the payload from a file ("-" for stdin)
      --header stringArray   message header as name=value or name: value (repeatable)
  -h, --help                 help for publish
      --project string       owning Project name or ID (default: the profile's default Project)
      --request-id string    Idempotency key (at most 128 characters): retrying with the same value within 2 minutes publishes no second message
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub messages](minerva_pubsub_messages.md)	 - Publish a test message to a Topic or peek at its retained messages

