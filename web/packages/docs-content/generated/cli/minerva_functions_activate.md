## minerva functions activate

Run a version of a Function (deploy or roll back)

```
minerva functions activate <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for activate
      --project string       owning Project name or ID (default: the profile's default Project)
      --version string       FunctionVersion ID to run; a previous version is a rollback (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva functions](minerva_functions.md)	 - Manage Functions and their versions

