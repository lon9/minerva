## minerva workloads metrics

Print one metric series of an Application or Function

```
minerva workloads metrics [flags]
```

### Options

```
      --application string   Application name or ID (this or --function is required)
      --environment string   owning Environment name or ID (default: the profile's default Environment)
      --function string      Function name or ID (this or another workload flag is required)
  -h, --help                 help for metrics
      --metric string        series to read: request-rate, error-rate, latency-p50, latency-p95, latency-p99, cpu, memory or ready-replicas (required)
      --project string       owning Project name or ID (default: the profile's default Project)
      --since duration       how far back to read, e.g. 6h or 2d (at most 7d) (default 1h0m0s)
      --step duration        time between samples, at least 15s (0 = server chooses)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva workloads](minerva_workloads.md)	 - Read runtime logs and metrics of your workloads

