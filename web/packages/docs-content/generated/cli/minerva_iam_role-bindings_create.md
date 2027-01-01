## minerva iam role-bindings create

Bind a principal to a Role, scoped to a Project

```
minerva iam role-bindings create [flags]
```

### Options

```
  -h, --help                    help for create
      --principal-id string     member's principal id (required)
      --principal-type string   member's principal type: user, service_account, or group (required)
      --project string          owning Project name or ID (default: the profile's default Project)
      --role string             Role ID to bind (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam role-bindings](minerva_iam_role-bindings.md)	 - Manage IAM RoleBindings

