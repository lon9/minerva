## minerva-operator projects state

Show whether a Project is fully deleted and which cluster it runs on

### Synopsis

Read-only. Reports deleted=true only for the final DELETED tombstone; a Project still being deleted reports false. An unknown project ID reports deleted=false with an empty cluster rather than an error. Only succeeds when the credential is an Operator or a registered trusted system service.

```
minerva-operator projects state [flags]
```

### Options

```
  -h, --help             help for state
      --project string   Project ID (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects](minerva-operator_projects.md)	 - Inspect Projects across the platform: state, deletions and owners

