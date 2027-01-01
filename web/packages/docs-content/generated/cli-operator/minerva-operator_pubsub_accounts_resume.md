## minerva-operator pubsub accounts resume

Lift the suspension on a Project's Pub/Sub account

### Synopsis

Lifts the suspension so the account can connect and obtain credentials again. Idempotent. Only succeeds when the credential belongs to a registered trusted system service; any other caller, including an Operator, is refused.

```
minerva-operator pubsub accounts resume [flags]
```

### Options

```
  -h, --help             help for resume
      --project string   Project whose account to resume (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator pubsub accounts](minerva-operator_pubsub_accounts.md)	 - List, suspend and resume Pub/Sub accounts

