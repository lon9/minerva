## minerva functions update

Change a Function's settings

### Synopsis

Change a Function's settings. Only the settings you give flags for are changed; the rest are kept.
The name cannot be changed. If the Function changes while it is being updated, it is read again.

```
minerva functions update <name-or-id> [flags]
```

### Options

```
      --concurrency int32             requests one instance handles at a time, 1-100 (default 1)
      --cpu-limit string              CPU ceiling per instance, e.g. 500m
      --cpu-request string            guaranteed CPU per instance, e.g. 250m
      --display-name string           Function display name (on create, defaults to --name)
      --environment string            owning Environment name or ID (default: the profile's default Environment)
  -h, --help                          help for update
      --invocation-auth string        who may call the endpoint: iam (Bearer token holding function.functions.invoke) or public (no credentials) (default "iam")
      --max-instances int32           instance ceiling, 1-100 (default 10)
      --memory-limit string           memory ceiling per instance, e.g. 256Mi
      --memory-request string         guaranteed memory per instance, e.g. 128Mi
      --min-instances int32           instances kept running, at most 10 (0 scales to zero)
      --project string                owning Project name or ID (default: the profile's default Project)
      --schedule stringArray          cron-driven call as NAME|CRON|METHOD|PATH[|BODY], e.g. "nightly|0 3 * * *|POST|/run" (repeatable, UTC; replaces all schedules on update)
      --schedule-header stringArray   request header of a --schedule as NAME|KEY|VALUE, e.g. "nightly|Content-Type|application/json" (repeatable; NAME must be a --schedule of the same command)
      --timeout int32                 per-request time limit in seconds, 1-300 (default 30)
      --trigger stringArray           PubSub delivery as NAME|TOPIC|SUBSCRIPTION[|BATCH_SIZE[|PATH]], e.g. "orders|orders|thumbs|10|/events" (repeatable; the Subscription must exist; replaces all triggers on update)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva functions](minerva_functions.md)	 - Manage Functions and their versions

