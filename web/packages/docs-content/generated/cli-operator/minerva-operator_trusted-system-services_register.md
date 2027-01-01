## minerva-operator trusted-system-services register

Register a ServiceAccount as a trusted internal system service

```
minerva-operator trusted-system-services register [flags]
```

### Options

```
  -h, --help                       help for register
      --operator-endpoint string   optional: this service's ServiceOperatorService address (required if --service-name is set)
      --service-account string     ServiceAccount ID to trust (required)
      --service-group string       optional: the service this ServiceAccount belongs to; it joins that service's group, which receives the service's self-granted RoleBindings (ADR-0098). Several ServiceAccounts, such as one per workload cluster, can share it
      --service-name string        optional: register as a cataloged/activatable service reachable by this name (ADR-0029/0030)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator trusted-system-services](minerva-operator_trusted-system-services.md)	 - Manage the trusted internal system service registry (ADR-0025)

