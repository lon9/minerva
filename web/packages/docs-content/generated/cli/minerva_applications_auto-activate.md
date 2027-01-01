## minerva applications auto-activate

Show or switch automatic activation of Git-push Releases for an Environment

### Synopsis

Turn automatic activation on or off for an Environment. When on, a Release
created by a successful Git-push build becomes the active Release by itself
(rolled out per its rollout strategy). When off (the default) it is only
created and must be promoted by hand. Applies to every Application in the
Environment. Without an argument it shows the current value.

```
minerva applications auto-activate [on|off] [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for auto-activate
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

