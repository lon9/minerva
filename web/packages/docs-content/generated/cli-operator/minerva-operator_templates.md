## minerva-operator templates

Manage the common manifest templates of every Project

### Synopsis

A common template is readable, and applicable with their own permissions, by every Project that uses
the manifest service. It must not hold secret values.

### Options

```
  -h, --help   help for templates
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator](minerva-operator.md)	 - minerva-operator is the CLI for minerva Platform Operators
* [minerva-operator templates add-version](minerva-operator_templates_add-version.md)	 - Add a version to a common template
* [minerva-operator templates create](minerva-operator_templates_create.md)	 - Register a common template
* [minerva-operator templates delete](minerva-operator_templates_delete.md)	 - Delete a common template; what it created stays
* [minerva-operator templates get](minerva-operator_templates_get.md)	 - Print the manifest of a common template version
* [minerva-operator templates list](minerva-operator_templates_list.md)	 - List the common templates

