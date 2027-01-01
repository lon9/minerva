## minerva-operator templates create

Register a common template

```
minerva-operator templates create [flags]
```

### Options

```
      --description string   what it creates and what has to be prepared first
  -f, --file string          manifest file, or - for stdin (required)
  -h, --help                 help for create
      --name string          template name (required)
      --param stringArray    parameter as name[:string|integer|boolean][=default]; repeat for each
  -y, --yes                  skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator templates](minerva-operator_templates.md)	 - Manage the common manifest templates of every Project

