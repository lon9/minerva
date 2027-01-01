## minerva builds cancel

Cancel a Build that has not finished

### Synopsis

Cancel a PENDING or RUNNING Build. The Build Pod is stopped and the Build ends as Stopped (Cancelled); it is not a failure. Cancelling is asynchronous, so check `builds get` for the final state. A Build that already succeeded or failed cannot be cancelled.

```
minerva builds cancel <id> [flags]
```

### Options

```
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for cancel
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

