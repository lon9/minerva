## minerva plan

Show what apply would change, without changing anything

### Synopsis

Compare the resources declared in a manifest with the ones that exist and print the difference.
Nothing is written. A Config's secrets are compared by the names and versions it references.

```
minerva plan -f <manifest> [flags]
```

### Options

```
      --adopt                also record the manager on existing resources that carry none
      --environment string   Environment name; overrides metadata.environment
  -f, --file string          manifest file, or - for stdin (required)
      --force-prune          allow --prune to delete more than half of the resources the manager owns
  -h, --help                 help for plan
      --manager string       identifier recorded on the resources apply manages (default: one per Project)
      --project string       Project id or name; overrides metadata.project
      --prune                also delete the resources this manager marked that the manifest no longer declares (not Environments, unless --prune-environments, or Configs)
      --prune-environments   with --prune, also delete Environments this manager marked that the manifest does not declare or use; refused while one holds resources the manager does not own
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane

