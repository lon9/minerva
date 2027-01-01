## minerva github-app installations delete

Unlink a GitHub App installation from a Project

### Synopsis

Unlink the installation. It is refused while a github-app Git credential uses it. The installation
stays on GitHub: uninstall the App there to revoke its access.

```
minerva github-app installations delete <installation-id> [flags]
```

### Options

```
  -h, --help             help for delete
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

* [minerva github-app installations](minerva_github-app_installations.md)	 - Manage the GitHub App installations linked to a Project

