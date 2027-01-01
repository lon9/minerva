## minerva databases credentials read

Print the owner's password in plaintext (every call is audited)

### Synopsis

Print the owner's password in plaintext. Every call is audited. Prefer a Config database_ref, which hands
the value to the Pod without it ever being shown.

```
minerva databases credentials read <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for read
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases credentials](minerva_databases_credentials.md)	 - Read or rotate a Database owner's credentials

