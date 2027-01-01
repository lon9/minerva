## minerva workspaces create

Create a workspace

### Synopsis

Create a workspace. It has no network at all unless --internet is given, which needs the permission
workspace.workspaces.useInternet and cannot be changed later. --application opens TCP ports of Applications of
the Environment (a relay, Postgres, ...) and nothing else; it needs workspace.workspaces.useApplication. It is
deleted, with its files, after --ttl.

```
minerva workspaces create [flags]
```

### Options

```
      --application stringArray           let the workspace reach TCP ports of an Application of the Environment, as <name>:<port>[,<port>...] (repeatable, at most 4; needs workspace.workspaces.useApplication). The workspace connects to <name>:<port>. Nothing else in the Environment is reachable; can be combined with --internet
      --display-name string               human-readable name (defaults to --name)
      --environment string                owning Environment name or ID (default: the profile's default Environment)
  -h, --help                              help for create
      --image minerva workspaces images   image to run, as minerva workspaces images lists (required)
      --internet                          allow egress to the public internet and DNS
      --name string                       unique name in the Environment (required)
      --plan string                       size: small (default), medium or large
      --project string                    owning Project name or ID (default: the profile's default Project)
      --task-id string                    id of the Task this workspace works for; it only names the Volume directory (tasks/<task-id>), with --volume
      --ttl duration                      lifetime, 1m to 24h (default 1h)
      --volume stringArray                show a ReadWriteMany Volume as <name-or-id>:<mount-path>[:<shared-mount-path>] (repeatable, at most 2; needs workspace.workspaces.mountVolume). The workspace gets its own directory of the Volume, and shared/ appears read-only at the optional second path. File locks do not work between workspaces
      --wait                              wait for the workspace to become available; exits non-zero if it fails
      --wait-timeout duration             how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva workspaces](minerva_workspaces.md)	 - Run commands in isolated, disposable containers

