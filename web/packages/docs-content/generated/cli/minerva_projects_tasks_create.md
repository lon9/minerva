## minerva projects tasks create

Create a Task

```
minerva projects tasks create [flags]
```

### Options

```
      --description string   what the work is for; kept after the task, so no secrets (required)
  -h, --help                 help for create
      --parent string        id of the parent Task
      --project string       owning Project name or ID (default: the profile's default Project)
      --request-id string    Idempotency key (at most 128 characters): retrying with the same value returns the Task the first call created
      --ttl duration         time until the Task expires, 5m to 168h (default 24h)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects tasks](minerva_projects_tasks.md)	 - Manage Tasks: temporary work that deletes its Environments when it ends

