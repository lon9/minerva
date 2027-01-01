## minerva ai credentials

Manage the LLM credentials (bring your own key) of an Organization or Project

### Synopsis

Manage the LLM credentials the AI features run on. A Project uses its own credential if it has one,
otherwise its Organization's. The API key is never accepted as a flag value (it would land in shell
history) and is never printed back: pass it on stdin with --api-key-stdin.

### Options

```
  -h, --help   help for credentials
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva ai](minerva_ai.md)	 - Use AI features and manage the LLM credentials behind them
* [minerva ai credentials create](minerva_ai_credentials_create.md)	 - Register an LLM credential (verified against the provider before it is saved)
* [minerva ai credentials delete](minerva_ai_credentials_delete.md)	 - Delete a credential and its stored key
* [minerva ai credentials disable](minerva_ai_credentials_disable.md)	 - Stop using a credential without deleting it
* [minerva ai credentials enable](minerva_ai_credentials_enable.md)	 - Resume using a credential
* [minerva ai credentials get](minerva_ai_credentials_get.md)	 - Show one credential (the key itself is never returned)
* [minerva ai credentials list](minerva_ai_credentials_list.md)	 - Show the credential of an Organization or Project (a scope holds at most one)
* [minerva ai credentials update](minerva_ai_credentials_update.md)	 - Change a credential's endpoint or models, or replace its key
* [minerva ai credentials verify](minerva_ai_credentials_verify.md)	 - Re-check a stored credential against its provider

