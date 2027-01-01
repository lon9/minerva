## minerva functions versions create

Create a version from a succeeded Build (no traffic until activated)

```
minerva functions versions create <name-or-id> [flags]
```

### Options

```
      --arg stringArray       container argument (repeatable)
      --build string          ID of the succeeded Build whose image the version runs (required)
      --command stringArray   override the image entrypoint (repeat per word)
      --config string         ConfigRevision name in the same Environment
      --entry-point string    Functions Framework function name
      --env stringArray       literal, non-secret NAME=VALUE environment variable (repeatable)
      --environment string    owning Environment name or ID (default: the profile's default Environment)
  -h, --help                  help for create
      --project string        owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva functions versions](minerva_functions_versions.md)	 - Manage a Function's versions

