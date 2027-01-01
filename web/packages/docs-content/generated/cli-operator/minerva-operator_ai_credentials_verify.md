## minerva-operator ai credentials verify

Re-check the stored credential against its provider

### Synopsis

Re-check the stored credential against its provider. A provider-side failure is not a command error:
it is shown in LAST ERROR so you can fix the key or endpoint.

```
minerva-operator ai credentials verify <id> [flags]
```

### Options

```
  -h, --help   help for verify
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator ai credentials](minerva-operator_ai_credentials.md)	 - Manage the Operator LLM credential (bring your own key)

