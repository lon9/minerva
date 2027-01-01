## minerva-operator metering usage-across-projects

Rank every Project by its usage of one meter

```
minerva-operator metering usage-across-projects [flags]
```

### Options

```
      --end string     window end, exclusive: UTC date or RFC 3339 (required)
  -h, --help           help for usage-across-projects
      --limit int      maximum number of results (0 = unlimited)
      --meter string   meter to rank by, as listed by the meters list (required)
      --start string   window start, inclusive: UTC date or RFC 3339 (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator metering](minerva-operator_metering.md)	 - Inspect usage across Organizations and Projects, export it, and check collectors

