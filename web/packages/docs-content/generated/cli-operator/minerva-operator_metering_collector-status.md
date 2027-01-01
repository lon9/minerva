## minerva-operator metering collector-status

Show usage collection health per source over the last 7 days

### Synopsis

Use it to tell whether usage figures can be trusted: failing periods, lag and closed gaps per source.

```
minerva-operator metering collector-status [flags]
```

### Options

```
  -h, --help   help for collector-status
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator metering](minerva-operator_metering.md)	 - Inspect usage across Organizations and Projects, export it, and check collectors

