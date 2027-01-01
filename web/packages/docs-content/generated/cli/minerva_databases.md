## minerva databases

Manage managed PostgreSQL Databases, their credentials and backups

### Options

```
  -h, --help   help for databases
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva databases backups](minerva_databases_backups.md)	 - List and trigger a Database's base backups
* [minerva databases connection](minerva_databases_connection.md)	 - Show how to reach a Database (no password; reachable only from inside the Environment)
* [minerva databases create](minerva_databases_create.md)	 - Create a Database (provisioning continues in the background)
* [minerva databases credentials](minerva_databases_credentials.md)	 - Read or rotate a Database owner's credentials
* [minerva databases delete](minerva_databases_delete.md)	 - Delete a Database and its data (clear deletion protection first)
* [minerva databases get](minerva_databases_get.md)	 - Show a Database
* [minerva databases list](minerva_databases_list.md)	 - List Databases in an Environment
* [minerva databases restore](minerva_databases_restore.md)	 - Create a new Database from another Database's backups (point-in-time recovery)
* [minerva databases restore-points](minerva_databases_restore-points.md)	 - Show how far back a Database can be restored to
* [minerva databases start](minerva_databases_start.md)	 - Resume a stopped Database
* [minerva databases stop](minerva_databases_stop.md)	 - Hibernate a Database: Pods are removed, volumes and data stay
* [minerva databases update](minerva_databases_update.md)	 - Change a Database's display name, version, plan, storage, HA, deletion protection or extensions
* [minerva databases usage](minerva_databases_usage.md)	 - Show a Database's storage and connection use

