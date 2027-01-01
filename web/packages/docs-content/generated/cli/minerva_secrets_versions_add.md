## minerva secrets versions add

Add a new value to a secret, read from a file or stdin

```
minerva secrets versions add <name-or-id> --data-file <path|-> [flags]
```

### Examples

```
  printf %s "$PASSWORD" | minerva secrets versions add db-password --data-file -
  minerva secrets versions add tls-key --data-file ./server.key
```

### Options

```
      --data-file string   file holding the value, or - for stdin
  -h, --help               help for add
      --project string     owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva secrets versions](minerva_secrets_versions.md)	 - Manage the versions of a secret

