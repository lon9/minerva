## minerva projects services disable

Disable a service for a Project

### Synopsis

Removes the service's enablement record. RoleBindings the service was granted are not revoked.

```
minerva projects services disable <service> [flags]
```

### Options

```
  -h, --help             help for disable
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

* [minerva projects services](minerva_projects_services.md)	 - Enable and disable platform services for a Project

