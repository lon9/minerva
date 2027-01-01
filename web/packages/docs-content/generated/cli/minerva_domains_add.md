## minerva domains add

Claim a hostname for a web Application or a Function and show the DNS records to publish

```
minerva domains add <hostname> [flags]
```

### Options

```
      --application string      web Application (name or id) that serves the domain (this or --function)
      --environment string      owning Environment name or ID (default: the profile's default Environment)
      --function string         Function (name or id) that serves the domain (this or --application)
  -h, --help                    help for add
      --project string          owning Project name or ID (default: the profile's default Project)
      --task string             id of the Task that owns the domain and deletes it when it ends
      --wait                    wait for the domain to be active (publish the DNS records meanwhile); exits non-zero if it fails
      --wait-timeout duration   how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva domains](minerva_domains.md)	 - Attach your own domains to web Applications and Functions

