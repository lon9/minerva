## minerva volumes

Manage persistent Volumes that Applications and Jobs mount

### Synopsis

A Volume is a disk of an Environment: single-writer (rwo, the default) or shared by Workspaces (rwx). It survives stopping an Application and is deleted only by `volumes delete`.
There is no backup, and a Volume is not for running a database (use `databases`).

### Options

```
  -h, --help   help for volumes
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva volumes create](minerva_volumes_create.md)	 - Create a Volume
* [minerva volumes delete](minerva_volumes_delete.md)	 - Delete a Volume and its data (clear deletion protection and unmount it first)
* [minerva volumes get](minerva_volumes_get.md)	 - Show a Volume
* [minerva volumes list](minerva_volumes_list.md)	 - List Volumes in an Environment
* [minerva volumes update](minerva_volumes_update.md)	 - Change a Volume's display name, size or deletion protection

