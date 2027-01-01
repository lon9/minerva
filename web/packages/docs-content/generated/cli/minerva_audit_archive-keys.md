## minerva audit archive-keys

Show the public keys that verify a Project's archive manifests

```
minerva audit archive-keys [flags]
```

### Options

```
  -h, --help             help for archive-keys
      --pem              print the keys as one PEM bundle instead of a table
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva audit](minerva_audit.md)	 - Query audit log events and manage retention policies

