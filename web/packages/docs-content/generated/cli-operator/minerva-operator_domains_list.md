## minerva-operator domains list

List live custom domains across every Project

```
minerva-operator domains list [flags]
```

### Options

```
  -h, --help              help for list
      --hostname string   only the domain with exactly this hostname
      --limit int         maximum number of results (0 = unlimited)
      --project string    only this Project's domains
      --state string      only domains in this state (e.g. active, pending_dns); default: every live state
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator domains](minerva-operator_domains.md)	 - Handle custom domain abuse across every Project (list, force-release, blocklist)

