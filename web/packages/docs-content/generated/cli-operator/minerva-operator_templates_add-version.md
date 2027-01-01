## minerva-operator templates add-version

Add a version to a common template

```
minerva-operator templates add-version <template-id> [flags]
```

### Options

```
  -f, --file string         manifest file, or - for stdin (required)
  -h, --help                help for add-version
      --param stringArray   parameter as name[:string|integer|boolean][=default]; repeat for each
  -y, --yes                 skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator templates](minerva-operator_templates.md)	 - Manage the common manifest templates of every Project

