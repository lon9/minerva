## minerva-operator config profiles create

Create (or replace) a named profile from this instance's public URL

### Synopsis

Fetches the instance's connection settings (OAuth2 client, login and token URLs, gateway
address) from <public-url>/iam/device/config and saves them in the profile.

```
minerva-operator config profiles create <name> --url <public-url> [flags]
```

### Options

```
      --endpoint string   gRPC gateway: host:port (plaintext) or https://host[:port] (TLS); only needed when the instance does not publish one
  -h, --help              help for create
      --url string        This instance's public URL, e.g. https://iam.example (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator config profiles](minerva-operator_config_profiles.md)	 - Manage named minerva instance profiles

