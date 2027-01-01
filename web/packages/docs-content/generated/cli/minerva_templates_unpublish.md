## minerva templates unpublish

Withdraw a published template from the Organization

### Synopsis

An owner of the Organization, or who may delete templates in the owning Project, can withdraw it.
--project is the owning Project.

```
minerva templates unpublish <template-id> [flags]
```

### Options

```
  -h, --help             help for unpublish
      --project string   owning Project name or ID (default: the profile's default Project)
  -y, --yes              skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva templates](minerva_templates.md)	 - Register and manage manifest templates

