## minerva builds logs

Print the log of a Build

### Synopsis

Print the archived log of a finished Build, verbatim. The log is archived shortly after the Build ends, so this fails while the Build is still running or when it has no log (existing-image Builds). With --follow, print the log as it is written and exit when the Build's containers have finished; this also works while the Build is running, and on a finished Build it prints the archived log.

```
minerva builds logs <id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -f, --follow               Stream the log as it is written, until the Build's containers have finished
  -h, --help                 help for logs
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva builds](minerva_builds.md)	 - Trigger and inspect Builds

