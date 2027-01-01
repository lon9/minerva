## minerva applications create

Create an Application

```
minerva applications create [flags]
```

### Options

```
      --access-auth string         who may call the public endpoint of a web application: iam (the default; callers need a Bearer token holding application.applications.invoke, and Authorization is not forwarded to the app) or public (anyone; choose it for apps opened in a browser)
      --cpu-limit string           CPU ceiling per replica, e.g. 500m
      --cpu-request string         guaranteed CPU per replica, e.g. 250m
      --display-name string        Human-readable name (defaults to --name)
      --environment string         owning Environment name or ID (default: the profile's default Environment)
  -h, --help                       help for create
      --kind string                web (exposed over HTTP with a default hostname) or worker (runs unexposed); immutable (default "web")
      --max-replicas int32         highest replica count, at least --min-replicas
      --memory-limit string        memory ceiling per replica, e.g. 256Mi
      --memory-request string      guaranteed memory per replica, e.g. 128Mi
      --min-replicas int32         lowest replica count, at least 1 (scaling flags must be given together)
      --name string                Unique name in the Environment, shared with Functions (required): a DNS-1035 label of at most 40 characters; immutable. For a web application it is the base of the default hostname
      --project string             owning Project name or ID (default: the profile's default Project)
      --request-id string          Idempotency key (at most 128 characters): retrying with the same value and --name returns the application the first call created instead of failing as already existing
      --scaling-metric string      resource the autoscaler follows: cpu or memory
      --target-utilization int32   target average utilization percentage, 1-100
      --volume stringArray         mount a Volume as <name-or-id>:<absolute-path> (repeatable; on update the given list replaces all mounts). An Application with a ReadWriteOnce Volume runs exactly one replica
      --wait                       wait for the Application to be set up (it serves nothing until a Release is promoted); exits non-zero if it fails
      --wait-timeout duration      how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva applications](minerva_applications.md)	 - Create and manage Applications

