## minerva iam groups add-member

Add a member (User, ServiceAccount, or Group) to a Group

```
minerva iam groups add-member <group-id> [flags]
```

### Options

```
  -h, --help                    help for add-member
      --principal-id string     member's principal id (required)
      --principal-type string   member's principal type: user, service_account, or group (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva iam groups](minerva_iam_groups.md)	 - Manage IAM Groups

