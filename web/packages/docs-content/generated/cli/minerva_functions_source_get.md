## minerva functions source get

Print or save the files a version was deployed from

### Synopsis

Print the files of a version that was deployed with --source-dir (or the Console editor), each under its path.
Without --version it shows the version the Function runs. --out-dir writes the files into a directory instead.

```
minerva functions source get <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for get
      --out-dir string       write the files into this directory instead of printing them
      --project string       owning Project name or ID (default: the profile's default Project)
      --version string       FunctionVersion ID (default: the version the Function runs)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva functions source](minerva_functions_source.md)	 - Show the source of an inline-deployed version

