## minerva-operator metering export

Export raw usage rows across every tenant (audited)

### Synopsis

Writes the usage rows of every tenant over a window. Reads every tenant's data, so --reason is required and is recorded in the audit log as metering.usage.export.

```
minerva-operator metering export [flags]
```

### Options

```
      --end string            window end, exclusive: UTC date or RFC 3339 (required)
      --granularity string    hour or day (required); hour is kept for the last retention window only
  -h, --help                  help for export
      --limit int             maximum number of rows (0 = unlimited)
      --organization string   only this Organization's rows
      --project string        only this Project's rows
      --reason string         why the usage is exported; goes to the audit log (required)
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

