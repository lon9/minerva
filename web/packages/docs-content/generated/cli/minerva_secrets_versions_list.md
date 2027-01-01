## minerva secrets versions list

List a secret's versions, newest first

```
minerva secrets versions list <name-or-id> [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva secrets versions](minerva_secrets_versions.md)	 - Manage the versions of a secret

