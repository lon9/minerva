## minerva-operator users deactivate

Deactivate a user: no login, no refresh, every authorization check denies them

### Synopsis

Deactivate a user, for example when they leave or their account is compromised (ADR-0139).
They cannot log in or refresh, IAM authorization denies them, and their sessions and refresh tokens are
revoked. Access tokens already issued keep working on paths that do not ask IAM for at most 10 minutes.
You cannot deactivate yourself. Undo it with 'users reactivate'.

```
minerva-operator users deactivate [flags]
```

### Options

```
  -h, --help          help for deactivate
      --user string   User ID to deactivate (required; find it with 'users list')
  -y, --yes           skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator users](minerva-operator_users.md)	 - Look up users across every Organization (Operator only)

