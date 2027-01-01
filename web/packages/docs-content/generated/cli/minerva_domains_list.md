## minerva domains list

List a Project's custom domains

```
minerva domains list [flags]
```

### Options

```
      --application string   only domains of this Application
      --environment string   only domains of this Environment (name or ID)
      --function string      only domains of this Function
  -h, --help                 help for list
      --hostname string      only the domain with this hostname
      --limit int            maximum number of results (0 = unlimited)
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva domains](minerva_domains.md)	 - Attach your own domains to web Applications and Functions

