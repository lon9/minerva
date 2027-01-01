## minerva-operator trusted-grants project-admin

Bind the admin basic role on a Project to a principal (trusted-only)

### Synopsis

Bind the admin basic role on a Project to a principal (ADR-0031). TRUSTED-ONLY: this succeeds only
with a trusted system service's ServiceAccount credentials. An Operator credential is refused. The admin
role is resolved server-side, so no role id is passed.

```
minerva-operator trusted-grants project-admin [flags]
```

### Options

```
  -h, --help                    help for project-admin
      --principal-id string     ID of the principal (required)
      --principal-type string   user, service_account, or group (required)
      --project string          Project ID to grant admin on (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator trusted-grants](minerva-operator_trusted-grants.md)	 - RoleBinding grants reserved for trusted system services (trusted-only, ADR-0031/0098)

