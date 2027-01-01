## minerva-operator trusted-grants service-group

Bind a predefined role on a Project to the caller's service group (trusted-only)

### Synopsis

Bind a predefined role on a Project to the caller's own service group (ADR-0098). TRUSTED-ONLY: this
succeeds only with a trusted system service's ServiceAccount credentials, and the grantee is that
service's group, not a field you pass. The role must be listed in the service's grantable roles, and
an Operator credential is refused. AlreadyExists means the binding is already in place.

```
minerva-operator trusted-grants service-group [flags]
```

### Options

```
  -h, --help             help for service-group
      --project string   Project ID to grant the role on (required)
      --role string      predefined role name the service declared as grantable (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator trusted-grants](minerva-operator_trusted-grants.md)	 - RoleBinding grants reserved for trusted system services (trusted-only, ADR-0031/0098)

