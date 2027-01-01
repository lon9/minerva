## minerva-operator catalog register-role

Register or overwrite a predefined role's permission set

### Synopsis

Register a predefined role, or overwrite the permission set of an existing role with the same
name. An overwrite replaces the old set without keeping a copy. Also callable by a trusted system service.

```
minerva-operator catalog register-role [flags]
```

### Options

```
  -h, --help                         help for register-role
      --name string                  role name, such as 'roles/application.viewer' (required)
      --permission-key stringArray   permission key to include; repeat for each (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator catalog](minerva-operator_catalog.md)	 - Register permission keys and predefined roles in the IAM permission catalog (ADR-0029)

