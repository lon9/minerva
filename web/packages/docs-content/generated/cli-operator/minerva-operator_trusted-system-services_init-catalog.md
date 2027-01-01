## minerva-operator trusted-system-services init-catalog

Pull a registered service's permission/predefined-role catalog and register it with IAM (ADR-0029)

```
minerva-operator trusted-system-services init-catalog [flags]
```

### Options

```
  -h, --help                  help for init-catalog
      --service-name string   the service_name registered via 'trusted-system-services register --service-name' (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator trusted-system-services](minerva-operator_trusted-system-services.md)	 - Manage the trusted internal system service registry (ADR-0025)

