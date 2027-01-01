## minerva export

Write a Project's existing resources as a manifest

### Synopsis

Read a Project's live resources and print them as a manifest that `minerva apply` accepts.
The manifest goes to stdout (redirect it to a file); anything that could not be exported is reported on stderr.
Only the latest revision of each Config is written, and secret values are never exported: a Config
references its secrets by name and version.

```
minerva export --project <project> [flags]
```

### Options

```
      --environment string   export only this Environment and what lives in it
  -h, --help                 help for export
      --project string       Project id or name (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane

