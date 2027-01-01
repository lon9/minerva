## minerva iam roles create

Create a custom Role

```
minerva iam roles create [flags]
```

### Options

```
  -h, --help                     help for create
      --name string              Role name (required)
      --permission stringArray   permission_key to grant (repeatable)
      --project string           owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam roles](minerva_iam_roles.md)	 - Manage IAM Roles (custom roles only are writable)

