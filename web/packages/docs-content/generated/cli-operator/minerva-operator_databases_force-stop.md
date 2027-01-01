## minerva-operator databases force-stop

Hibernate a Database regardless of its owner's wishes

### Synopsis

Stops the Database for abuse or capacity response. The owner can start it again. The reason goes to the owning Project's audit log so the tenant can see why it was stopped.

```
minerva-operator databases force-stop [flags]
```

### Options

```
      --database string      Database to stop (required)
      --environment string   Environment the Database belongs to (required)
  -h, --help                 help for force-stop
      --project string       Project that owns the Database (required)
      --reason string        why the Database is stopped; goes to the owning Project's audit log (required)
  -y, --yes                  skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator databases](minerva-operator_databases.md)	 - Inspect and stop Databases across every Project

