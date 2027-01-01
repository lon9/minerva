## minerva workloads logs

Print the runtime logs of an Application, Function or Job

```
minerva workloads logs [flags]
```

### Options

```
      --application string   Application name or ID (this or --function or --job is required)
      --container string     only this container (exact name)
      --contains string      only lines containing this text (case-sensitive)
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -f, --follow               keep streaming new lines
      --function string      Function name or ID (this or another workload flag is required)
  -h, --help                 help for logs
      --job string           Job name or ID (this, --application or --function is required)
      --limit int32          maximum number of lines (0 = server default)
      --min-level string     only lines at this level or above: info, warn or error (lines without a recognisable level are left out)
      --pod string           only this Pod (exact name)
      --project string       owning Project name or ID (default: the profile's default Project)
      --since duration       only logs newer than this, e.g. 30m or 1d (0 = server default)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva workloads](minerva_workloads.md)	 - Read runtime logs and metrics of your workloads

