## minerva-operator trusted-system-services lookup

Show the trusted system service registered under a service name

### Synopsis

Show the trusted system service registered under a service name, including its operator endpoint
and service group. Fails with NOT_FOUND when no such service is registered.

```
minerva-operator trusted-system-services lookup [flags]
```

### Options

```
  -h, --help                  help for lookup
      --service-name string   service name registered via 'register --service-name' (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator trusted-system-services](minerva-operator_trusted-system-services.md)	 - Manage the trusted internal system service registry (ADR-0025)

