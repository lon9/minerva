## minerva applications proxy

Open a signed-in-only Application in a browser through a local proxy

### Synopsis

Listens on 127.0.0.1 and forwards to the Application's URL, adding your access token. Nothing about the Application or your permissions changes, and the Application does not receive the token. While it runs, any program on this computer can reach the Application as you. Stop it with Ctrl-C.

```
minerva applications proxy <name-or-id> [flags]
```

### Options

```
      --ca-cert string           PEM file of a CA to trust for the Application's certificate
      --connect-address string   host:port to connect to instead of resolving the Application's hostname (local development)
      --environment string       owning Environment name or ID (default: the profile's default Environment)
  -h, --help                     help for proxy
      --port int                 local port (0 picks a free one)
      --project string           owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva applications](minerva_applications.md)	 - Create and manage Applications

