## minerva templates create

Register a manifest as a new template

```
minerva templates create [flags]
```

### Options

```
      --description string    what it creates and what has to be prepared first
  -f, --file minerva export   manifest file, or - for stdin, such as the output of minerva export (required)
  -h, --help                  help for create
      --name string           template name (required)
      --param stringArray     parameter as name[:string|integer|boolean][=default]; repeat for each
      --project string        owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva templates](minerva_templates.md)	 - Register and manage manifest templates

