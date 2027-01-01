## minerva iam roles list

List Roles (global basic/predefined roles, plus --project's custom roles)

```
minerva iam roles list [flags]
```

### Options

```
  -h, --help             help for list
      --limit int        maximum number of results (0 = unlimited)
      --project string   also include this Project's custom roles (omit for global roles only) (name or ID)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam roles](minerva_iam_roles.md)	 - Manage IAM Roles (custom roles only are writable)

