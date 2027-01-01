## minerva releases list

List an Application's Releases

```
minerva releases list [flags]
```

### Options

```
      --application string   Application (name or id) whose Releases to list (required)
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for list
      --limit int            maximum number of results (0 = unlimited)
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva releases](minerva_releases.md)	 - Create, inspect, promote and roll back Releases

