## minerva projects list

List Projects

### Synopsis

List Projects. Deleted tombstones are hidden unless --all is given; a Project pending deletion shows STATE delete-requested and RESTORABLE_UNTIL.

```
minerva projects list [flags]
```

### Options

```
      --all         include deleted Projects
  -h, --help        help for list
      --limit int   maximum number of results (0 = unlimited)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects](minerva_projects.md)	 - Manage Projects and Environments

