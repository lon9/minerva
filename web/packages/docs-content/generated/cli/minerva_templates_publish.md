## minerva templates publish

Publish a version to the Project's Organization

### Synopsis

Everyone who lists templates in a Project of the Organization then reads the whole manifest of that
version, parameter defaults included. Only an owner of the Organization can publish. Adding a version
later does not change what is published.

```
minerva templates publish <template-id> [flags]
```

### Options

```
  -h, --help             help for publish
      --project string   owning Project name or ID (default: the profile's default Project)
      --version int32    version to publish (required)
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

