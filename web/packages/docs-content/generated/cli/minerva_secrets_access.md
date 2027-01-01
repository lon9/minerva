## minerva secrets access

Write a secret's value to stdout, and nothing else

### Synopsis

Write the value of a secret to stdout exactly as stored: no header, no trailing newline, and --output
is ignored. Without --version it is the highest enabled version. Needs secret.versions.access.

```
minerva secrets access <name> [flags]
```

### Options

```
  -h, --help             help for access
      --project string   owning Project name or ID (default: the profile's default Project)
      --version int32    version number (0 = latest enabled)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva secrets](minerva_secrets.md)	 - Manage secrets and their versions

