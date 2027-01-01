## minerva templates

Register and manage manifest templates

### Synopsis

A template is a manifest with parameters, registered in a Project and applied from the Web Console
or an MCP client. In a string value, ${name} stands for a parameter and $${ for a literal ${.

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

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva templates add-version](minerva_templates_add-version.md)	 - Add a new version to a template
* [minerva templates create](minerva_templates_create.md)	 - Register a manifest as a new template
* [minerva templates delete](minerva_templates_delete.md)	 - Delete a template; what it created stays
* [minerva templates get](minerva_templates_get.md)	 - Print the manifest of a template version
* [minerva templates list](minerva_templates_list.md)	 - List the templates of a Project
* [minerva templates publish](minerva_templates_publish.md)	 - Publish a version to the Project's Organization
* [minerva templates unpublish](minerva_templates_unpublish.md)	 - Withdraw a published template from the Organization

