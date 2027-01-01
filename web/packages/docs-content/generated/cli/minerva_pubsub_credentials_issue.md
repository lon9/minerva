## minerva pubsub credentials issue

Issue a short-lived NATS credential limited to one Topic (publish) or one Subscription (consume)

### Synopsis

Issue a short-lived NATS credential limited to one Topic (--topic, publish only)
or one Subscription (--subscription, consume and ack only).

Without --public-key a fresh NKey pair is generated locally and the output is
a NATS .creds file (JWT plus the private seed) that nats clients accept
directly. The seed never leaves this machine.

The credential only lets the client receive replies on its own inbox
(_INBOX.<public key>, printed as "Inbox prefix"). Connect with that inbox
prefix, e.g. nats.CustomInboxPrefix(...) in nats.go or --inbox-prefix in the
nats CLI; the client default _INBOX.> is refused. With --public-key only the JWT
is printed; the matching private key stays with you.

```
minerva pubsub credentials issue [flags]
```

### Options

```
  -h, --help                        help for issue
      --out string                  write the credential to this file (mode 0600) instead of stdout
      --project string              owning Project name or ID (default: the profile's default Project)
      --public-key string           NKey user public key (starts with U); omit to generate a key pair and get a .creds file
      --subscription string         Subscription (name or id) to consume from
      --subscription-topic string   Topic (name or id) holding --subscription; only needed when that name exists in more than one Topic
      --topic string                Topic (name or id) to publish to
      --ttl duration                credential lifetime, e.g. 1h (0 = platform default; maximum 24h)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva pubsub credentials](minerva_pubsub_credentials.md)	 - Issue and revoke NATS credentials for publishing and consuming

