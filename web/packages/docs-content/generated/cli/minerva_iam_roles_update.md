## minerva iam roles update

Replace a custom Role's name and permissions

```
minerva iam roles update <role-id> [flags]
```

### Options

```
  -h, --help                     help for update
      --name string              new Role name (required)
      --permission stringArray   permission_key to grant (repeatable); replaces the existing set
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam roles](minerva_iam_roles.md)	 - Manage IAM Roles (custom roles only are writable)

