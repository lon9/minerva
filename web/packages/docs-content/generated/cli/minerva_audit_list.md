## minerva audit list

List audit log events

```
minerva audit list [flags]
```

### Options

```
      --action string          filter by action (e.g. iam.rolebindings.create)
      --actor-id string        filter by actor ID
      --actor-type string      filter by actor type: user, service_account, or operator
      --end string             only events at/before this time: UTC date or RFC 3339
  -h, --help                   help for list
      --limit int              maximum number of results (0 = unlimited)
      --outcome string         filter by outcome: success, denied, or error
      --project string         owning Project name or ID (default: the profile's default Project)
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

* [minerva audit](minerva_audit.md)	 - Query audit log events and manage retention policies

