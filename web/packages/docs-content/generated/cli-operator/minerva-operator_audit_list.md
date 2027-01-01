## minerva-operator audit list

List platform audit log events

```
minerva-operator audit list [flags]
```

### Options

```
      --action string          filter by action
      --actor-id string        filter by actor ID
      --actor-type string      filter by actor type: user, service_account, or operator
      --end string             only events at/before this time: UTC date or RFC 3339
  -h, --help                   help for list
      --limit int              maximum number of results (0 = unlimited)
      --outcome string         filter by outcome: success, denied, or error
      --resource-id string     filter by resource ID
      --resource-type string   filter by resource type
      --start string           only events at/after this time: UTC date or RFC 3339
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator audit](minerva-operator_audit.md)	 - Read the platform audit log as an Operator

