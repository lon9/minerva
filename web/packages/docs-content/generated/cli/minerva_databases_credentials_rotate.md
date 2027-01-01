## minerva databases credentials rotate

Replace the owner's password

### Synopsis

Replace the owner's password. Pods that were handed the old value keep it until they restart, and a Function
needs a new version; the ConfigRevisions that expose the credentials are listed afterwards.

```
minerva databases credentials rotate <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for rotate
      --project string       owning Project name or ID (default: the profile's default Project)
  -y, --yes                  skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva databases credentials](minerva_databases_credentials.md)	 - Read or rotate a Database owner's credentials

