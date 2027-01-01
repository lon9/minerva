## minerva-operator domains blocklist add

Block a hostname (exact match) from being claimed

### Synopsis

Idempotent. Domains that already hold the hostname are not released; use force-release for those.

```
minerva-operator domains blocklist add [flags]
```

### Options

```
  -h, --help              help for add
      --hostname string   hostname to block (required)
      --reason string     why the hostname is blocked (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator domains blocklist](minerva-operator_domains_blocklist.md)	 - Manage hostnames that cannot be claimed as custom domains

