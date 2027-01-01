## minerva volumes create

Create a Volume

```
minerva volumes create [flags]
```

### Options

```
      --access-mode string      rwo (default): one Application or non-overlapping Jobs; rwx: shared by several Workspaces and one Application, needs RWX enabled on the platform, file locks do not work across Workspaces; immutable
      --deletion-protection     refuse deletion until cleared (default true; pass =false to allow delete) (default true)
      --display-name string     human-readable name (defaults to --name)
      --environment string      owning Environment name or ID (default: the profile's default Environment)
  -h, --help                    help for create
      --name string             unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable
      --project string          owning Project name or ID (default: the profile's default Project)
      --size-gb int32           capacity in GiB, 1-10 (required)
      --task string             id of an open Task that owns the Volume and deletes it, with its data, when it ends (needs the permission to delete Volumes too; with --deletion-protection the Task stays open)
      --wait                    wait for the Volume to be ready (an unused one may stay pending until first mounted); exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva volumes](minerva_volumes.md)	 - Manage persistent Volumes that Applications and Jobs mount

