## minerva configs list

List config revisions in an Environment

```
minerva configs list [flags]
```

### Options

```
      --config-name string   list only the revisions of this config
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

* [minerva configs](minerva_configs.md)	 - Create, inspect and delete Config revisions (environment variables for Releases and Functions)

