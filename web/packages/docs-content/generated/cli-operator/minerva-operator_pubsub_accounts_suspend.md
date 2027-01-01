## minerva-operator pubsub accounts suspend

Suspend a Project's Pub/Sub account and drop its connections

### Synopsis

Blocks the account: every live connection is dropped and new credentials are refused. Topics, subscriptions and retained messages are kept. The reason is recorded in the audit log. Idempotent; a suspended account keeps the first reason. Only succeeds when the credential belongs to a registered trusted system service; any other caller, including an Operator, is refused.

```
minerva-operator pubsub accounts suspend [flags]
```

### Options

```
  -h, --help             help for suspend
      --project string   Project whose account to suspend (required)
      --reason string    why the account is suspended; goes to the audit log (required)
  -y, --yes              skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator pubsub accounts](minerva-operator_pubsub_accounts.md)	 - List, suspend and resume Pub/Sub accounts

