## minerva applications update

Change an Application's display name, scaling policy, resources, access mode and Git-push builds

### Synopsis

Change an Application's display name, scaling policy, resources, access mode and Git-push builds.
Only the settings you give are changed; the rest are kept. The name cannot be changed.

The scaling policy, the resources and the Git-push settings are each replaced as
a whole: give every scaling flag, every resource value to keep (resource values
left out are cleared), and --git-url with --git-branch for any git flag.
--auto-build given without any other git flag only turns building on or off.
Pushes are authenticated by the secret from `applications rotate-webhook-secret`.

```
minerva applications update <name-or-id> [flags]
```

### Options

```
      --access-auth string         who may call the public endpoint of a web application: iam (the default; callers need a Bearer token holding application.applications.invoke, and Authorization is not forwarded to the app) or public (anyone; choose it for apps opened in a browser); leave out to keep the current mode
      --auto-build                 build on push; --auto-build=false keeps the settings but stops building (given alone, it changes only this) (default true)
      --cpu-limit string           CPU ceiling per replica, e.g. 500m
      --cpu-request string         guaranteed CPU per replica, e.g. 250m
      --display-name string        new Application display name (leave out to keep it)
      --environment string         owning Environment name or ID (default: the profile's default Environment)
      --git-branch string          branch whose pushes trigger a Build (required with --git-url)
      --git-builder string         build tool: buildpacks (default) or buildkit; arm64 clusters support only buildkit, which is then the default
      --git-context-dir string     directory inside the repository to build, e.g. services/api (default: the repository root)
      --git-credential string      GitCredential used to clone a private repository; a GitHub App credential also supplies the repository URL
      --git-dockerfile string      Dockerfile to build, as a path from the repository root, e.g. deploy/Dockerfile.api; needs --git-builder buildkit (default: <context dir>/Dockerfile)
      --git-url string             Git repository to build on push, https:// or ssh:// (git flags replace the settings as a whole); optional with a GitHub App --git-credential, which names the repository
  -h, --help                       help for update
      --max-replicas int32         highest replica count, at least --min-replicas
      --memory-limit string        memory ceiling per replica, e.g. 256Mi
      --memory-request string      guaranteed memory per replica, e.g. 128Mi
      --min-replicas int32         lowest replica count, at least 1 (scaling flags must be given together)
      --project string             owning Project name or ID (default: the profile's default Project)
      --scaling-metric string      resource the autoscaler follows: cpu or memory
      --target-utilization int32   target average utilization percentage, 1-100
      --volume stringArray         mount a Volume as <name-or-id>:<absolute-path> (repeatable; on update the given list replaces all mounts). An Application with a ReadWriteOnce Volume runs exactly one replica
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva applications](minerva_applications.md)	 - Create and manage Applications

