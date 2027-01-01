## minerva-operator projects alerts list

List the alerts firing now in Alertmanager (read-only)

### Synopsis

Shows alerts that are active and neither silenced nor inhibited, without the always-firing Watchdog heartbeat. Fails with Unimplemented when Project Service has no Alertmanager configured.

```
minerva-operator projects alerts list [flags]
```

### Options

```
  -h, --help   help for list
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator projects alerts](minerva-operator_projects_alerts.md)	 - Inspect the alerts firing on the platform

