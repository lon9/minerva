## minerva applications suspend

Stop an Application's Pods while keeping its configuration

```
minerva applications suspend <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for suspend
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva applications](minerva_applications.md)	 - Create and manage Applications

