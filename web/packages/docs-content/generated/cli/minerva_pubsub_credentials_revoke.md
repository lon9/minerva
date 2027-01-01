## minerva pubsub credentials revoke

Revoke every credential issued so far to an NKey user public key

```
minerva pubsub credentials revoke <public-key> [flags]
```

### Options

```
  -h, --help             help for revoke
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub credentials](minerva_pubsub_credentials.md)	 - Issue and revoke NATS credentials for publishing and consuming

