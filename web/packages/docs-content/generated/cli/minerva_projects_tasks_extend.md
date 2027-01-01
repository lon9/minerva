## minerva projects tasks extend

Move a Task's expiry later

```
minerva projects tasks extend <task-id> [flags]
```

### Options

```
  -h, --help             help for extend
      --project string   owning Project name or ID (default: the profile's default Project)
      --ttl duration     new time until the Task expires (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects tasks](minerva_projects_tasks.md)	 - Manage Tasks: temporary work that deletes its Environments when it ends

