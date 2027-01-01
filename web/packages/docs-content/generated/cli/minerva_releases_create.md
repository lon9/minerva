## minerva releases create

Create a Release from a succeeded Build

### Synopsis

Create a Release from a succeeded Build.

Creating a Release does not deploy it: the Release stays PENDING until it is
promoted. Pass --promote to create and activate it in one step, or run
'minerva releases promote <id>' afterwards.

```
minerva releases create [flags]
```

### Options

```
      --analysis-profile string   platform analysis profile for canary steps (canary only)
      --application string        Application (name or id) the Release belongs to (required)
      --arg stringArray           argument passed to the container command (repeatable)
      --build string              ID of the succeeded Build whose image to run (required)
      --canary-step int32Slice    traffic percentage for a canary step, 1-100 (repeatable, canary only) (default [])
      --command stringArray       override the image entrypoint (repeatable, one element per flag)
      --config string             name of a ConfigRevision in the same Environment (optional)
      --env stringArray           literal, non-secret NAME=VALUE environment variable (repeatable)
      --environment string        owning Environment name or ID (default: the profile's default Environment)
  -h, --help                      help for create
      --liveness-probe string     liveness probe: tcp, http:/path or exec:command [arg...] (default: none)
      --port int32                container port traffic is routed to, 1-65535 (required for a web application; a worker may omit it or set an internal TCP port)
      --project string            owning Project name or ID (default: the profile's default Project)
      --promote                   activate the Release right after creating it (otherwise it stays In progress/AwaitingPromotion until 'releases promote')
      --readiness-probe string    readiness probe: tcp, http:/path or exec:command [arg...] (default: TCP check on the port)
      --request-id string         Idempotency key (at most 128 characters): retrying with the same value returns the release the first call created
      --rollout string            rolling (default) or canary
      --wait                      wait for the Release to become active (needs --promote); exits non-zero if it fails
      --wait-timeout duration     how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva releases](minerva_releases.md)	 - Create, inspect, promote and roll back Releases

