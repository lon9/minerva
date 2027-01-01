## minerva-operator users list

List every user on the platform, including their email addresses

### Synopsis

List every user on the platform regardless of Organization, with id and email. Use it to find a
user id, for example before 'operators grant'. The output contains personal data (email addresses).

```
minerva-operator users list [flags]
```

### Options

```
  -h, --help        help for list
      --limit int   maximum number of results (0 = unlimited)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator users](minerva-operator_users.md)	 - Look up users across every Organization (Operator only)

