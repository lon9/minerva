## minerva applications rotate-webhook-secret

Generate a new webhook secret for Git-push builds

### Synopsis

Generate a new webhook secret for Git-push builds. The previous secret stops
verifying immediately. The new one is shown only once: paste it into the Git
provider's webhook settings (GitHub: Secret, GitLab: Secret token).

```
minerva applications rotate-webhook-secret <name-or-id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for rotate-webhook-secret
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva applications](minerva_applications.md)	 - Create and manage Applications

