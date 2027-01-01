## minerva-operator metering organization-usage

Show one Organization's usage totals over a window

### Synopsis

Totals per meter (summed across services and clusters), or with --by-project the same totals per Project. A quantity of - means no complete day in the window; a non-zero INCOMPLETE_HOURS means the total is low.

```
minerva-operator metering organization-usage [flags]
```

### Options

```
      --by-project            show the per-Project breakdown instead of the Organization totals
      --end string            window end, exclusive: UTC date or RFC 3339 (required)
  -h, --help                  help for organization-usage
      --meter strings         meter to include (repeatable); default every meter
      --organization string   Organization to total (required)
      --start string          window start, inclusive: UTC date or RFC 3339 (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator metering](minerva-operator_metering.md)	 - Inspect usage across Organizations and Projects, export it, and check collectors

