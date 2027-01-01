## minerva secrets versions destroy

Erase a version's value for good

```
minerva secrets versions destroy <name-or-id> <version> [flags]
```

### Options

```
  -h, --help             help for destroy
      --project string   owning Project name or ID (default: the profile's default Project)
  -y, --yes              skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva secrets versions](minerva_secrets_versions.md)	 - Manage the versions of a secret

