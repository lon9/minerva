## minerva-operator trusted-system-services

Manage the trusted internal system service registry (ADR-0025)

### Options

```
  -h, --help   help for trusted-system-services
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator](minerva-operator.md)	 - minerva-operator is the CLI for minerva Platform Operators
* [minerva-operator trusted-system-services init-catalog](minerva-operator_trusted-system-services_init-catalog.md)	 - Pull a registered service's permission/predefined-role catalog and register it with IAM (ADR-0029)
* [minerva-operator trusted-system-services list](minerva-operator_trusted-system-services_list.md)	 - List registered trusted system services
* [minerva-operator trusted-system-services lookup](minerva-operator_trusted-system-services_lookup.md)	 - Show the trusted system service registered under a service name
* [minerva-operator trusted-system-services notification-recipient](minerva-operator_trusted-system-services_notification-recipient.md)	 - Deliver OPERATOR-scope notifications to a trusted ServiceAccount (ADR-0126)
* [minerva-operator trusted-system-services register](minerva-operator_trusted-system-services_register.md)	 - Register a ServiceAccount as a trusted internal system service
* [minerva-operator trusted-system-services registered-services](minerva-operator_trusted-system-services_registered-services.md)	 - List registered services and their operator endpoints (ADR-0075)
* [minerva-operator trusted-system-services revoke](minerva-operator_trusted-system-services_revoke.md)	 - Revoke trust for a ServiceAccount

