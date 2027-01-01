## minerva projects update

Rename a Project

### Synopsis

Renames an ACTIVE Project. Only the name can change; a Project pending deletion cannot be renamed.

```
minerva projects update <project> [flags]
```

### Options

```
  -h, --help          help for update
      --name string   new Project name (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects](minerva_projects.md)	 - Manage Projects and Environments

