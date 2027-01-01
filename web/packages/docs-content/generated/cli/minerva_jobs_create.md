## minerva jobs create

Create a Job from a succeeded Build

```
minerva jobs create [flags]
```

### Options

```
      --active-deadline int32     longest one run may take, in seconds, at most 21600 (default 3600)
      --arg stringArray           argument passed to the command (repeatable)
      --backoff-limit int32       how many times a failed Pod is retried within one run, 0-6 (default 0)
      --build string              ID of the succeeded Build whose image the Job runs
      --command stringArray       override the image entrypoint (repeatable, one element per flag)
      --concurrency string        forbid (default) or allow: what a scheduled run does while the previous one is going
      --config string             name of a ConfigRevision in the same Environment (optional)
      --cpu-limit string          CPU ceiling per replica, e.g. 500m
      --cpu-request string        guaranteed CPU per replica, e.g. 250m
      --display-name string       Job display name (on create, defaults to --name)
      --env stringArray           literal, non-secret NAME=VALUE environment variable (repeatable)
      --environment string        owning Environment name or ID (default: the profile's default Environment)
  -h, --help                      help for create
      --memory-limit string       memory ceiling per replica, e.g. 256Mi
      --memory-request string     guaranteed memory per replica, e.g. 128Mi
      --name string               unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable
      --project string            owning Project name or ID (default: the profile's default Project)
      --schedule jobs run         five-field cron expression in UTC, e.g. "0 3 * * *"; empty means run only with jobs run
      --starting-deadline int32   how late a scheduled run may still start, in seconds (default 60)
      --volume stringArray        mount a Volume as <name-or-id>:<absolute-path> (repeatable; on update the given list replaces all mounts). An Application with a ReadWriteOnce Volume runs exactly one replica
      --wait                      wait for the Job to be ready; exits non-zero if it fails
      --wait-timeout duration     how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva jobs](minerva_jobs.md)	 - Create, run and manage Jobs (run-to-completion workloads)

