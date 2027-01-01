## minerva jobs run

Start one run of a Job now

```
minerva jobs run <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for run
      --project string       owning Project name or ID (default: the profile's default Project)
      --request-id string    Idempotency key (at most 128 characters): retrying with the same value returns the run the first call started
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva jobs](minerva_jobs.md)	 - Create, run and manage Jobs (run-to-completion workloads)

