## minerva-operator ai credentials

Manage the Operator LLM credential (bring your own key)

### Synopsis

Manage the Operator's single LLM credential. The API key is never accepted as a flag value (it would
land in shell history) and is never printed back: pass it on stdin with --api-key-stdin.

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

* [minerva-operator ai](minerva-operator_ai.md)	 - Manage the Operator's own LLM credential
* [minerva-operator ai credentials create](minerva-operator_ai_credentials_create.md)	 - Register the Operator credential (verified against the provider before it is saved)
* [minerva-operator ai credentials delete](minerva-operator_ai_credentials_delete.md)	 - Delete the Operator credential and its stored key
* [minerva-operator ai credentials disable](minerva-operator_ai_credentials_disable.md)	 - Stop using the credential without deleting it
* [minerva-operator ai credentials enable](minerva-operator_ai_credentials_enable.md)	 - Resume using the credential
* [minerva-operator ai credentials get](minerva-operator_ai_credentials_get.md)	 - Show the Operator credential (the key itself is never returned)
* [minerva-operator ai credentials update](minerva-operator_ai_credentials_update.md)	 - Change the credential's endpoint or models, or replace its key
* [minerva-operator ai credentials verify](minerva-operator_ai_credentials_verify.md)	 - Re-check the stored credential against its provider

