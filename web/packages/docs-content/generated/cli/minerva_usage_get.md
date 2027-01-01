## minerva usage get

Print the metered usage of a Project

### Synopsis

Print the metered usage of a Project as one row per period, meter (and service with --group-by service).
QUANTITY is the base unit the server stores; DISPLAY is the same value converted for reading.
Quantities integrate what was allocated, not what was actually used. A period that is not complete is
missing data for part of it, and a period without any complete data shows no quantity (not 0).

```
minerva usage get [flags]
```

### Options

```
      --granularity string    period of one row: hour, day or month (UTC) (default "day")
      --group-by string       none sums the services; service splits each meter by the service that produced it (default "none")
  -h, --help                  help for get
      --meter strings         only these meters (see 'usage meters'); repeatable
      --organization string   read as an owner of this Organization, which also works for a deleted Project (give its id with --project)
      --project string        owning Project name or ID (default: the profile's default Project)
      --service strings       only these services; repeatable
      --since duration        how far back to read, e.g. 36h or 7d (hour granularity: at most 7d, day: 400d, month: 732d) (default 7d)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva usage](minerva_usage.md)	 - Read the metered usage of your Projects

