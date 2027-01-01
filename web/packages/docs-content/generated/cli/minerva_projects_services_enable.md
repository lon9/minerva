## minerva projects services enable

Enable a service (e.g. application, build, release) for a Project

### Synopsis

Accepts the enablement and returns. Authorization applies it a few seconds later: until
`project services list` shows the service ACTIVE, its commands may fail with "service is not enabled".
Pass --wait to return once it is active.

```
minerva projects services enable <service> [flags]
```

### Options

```
  -h, --help                    help for enable
      --project string          owning Project name or ID (default: the profile's default Project)
      --wait                    wait for the service to become active; exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects services](minerva_projects_services.md)	 - Enable and disable platform services for a Project

