## minerva-operator access-requests create

Submit an access request for a role on a Project as the calling Operator

### Synopsis

Submit an access request as the calling Operator. The requester is always you. The request stays
pending until a Project administrator approves or rejects it, and approval alone creates the role binding.

```
minerva-operator access-requests create [flags]
```

### Options

```
  -h, --help             help for create
      --project string   Project ID the role applies to (required)
      --reason string    why the access is needed
      --role string      requested role ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator access-requests](minerva-operator_access-requests.md)	 - Submit, withdraw, and review the platform-wide Project access request queue (ADR-0023)

