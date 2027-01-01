## minerva-operator domains blocklist remove

Lift the block on a hostname

```
minerva-operator domains blocklist remove [flags]
```

### Options

```
  -h, --help              help for remove
      --hostname string   hostname to unblock (required)
  -y, --yes               skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator domains blocklist](minerva-operator_domains_blocklist.md)	 - Manage hostnames that cannot be claimed as custom domains

