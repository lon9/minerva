## minerva projects agent-limits set

Change the limits; a limit you do not give keeps its value

```
minerva projects agent-limits set [flags]
```

### Options

```
  -h, --help                        help for set
      --max-open-tasks int          open Tasks one agent may have (1-1000)
      --max-task-environments int   Environments one agent's Tasks may own (1-1000)
      --project string              owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects agent-limits](minerva_projects_agent-limits.md)	 - Show or change how much one agent may have open in a Project

