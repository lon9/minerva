## minerva functions invoke

Call a Function's public URL with your access token

### Synopsis

Sends one HTTP request to the Function's hostname. The access token of the active profile is sent as a bearer token unless the Function's invocation auth is public. The response body is written to stdout; a non-2xx status is reported as an error.

```
minerva functions invoke <name-or-id> [flags]
```

### Options

```
  -d, --data string          request body
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -H, --header stringArray   extra request header 'Name: value' (repeatable)
  -h, --help                 help for invoke
  -X, --method string        HTTP method (default "GET")
      --path string          request path and query (default "/")
      --project string       owning Project name or ID (default: the profile's default Project)
      --scheme string        URL scheme (http only for local development) (default "https")
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva functions](minerva_functions.md)	 - Manage Functions and their versions

