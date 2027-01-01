## minerva-operator catalog register-permission

Idempotently register one permission key under a service

### Synopsis

Idempotently register one permission key under a service with the tier that decides which
basic roles (reader, writer, admin) receive it. Services normally do this themselves; use this
only to seed or repair an entry by hand. Also callable by a trusted system service.

```
minerva-operator catalog register-permission [flags]
```

### Options

```
  -h, --help                    help for register-permission
      --permission-key string   permission key, such as 'application.deploy' (required)
      --service string          providing service name, such as 'application' (required)
      --tier string             reader, writer, or admin (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator catalog](minerva-operator_catalog.md)	 - Register permission keys and predefined roles in the IAM permission catalog (ADR-0029)

