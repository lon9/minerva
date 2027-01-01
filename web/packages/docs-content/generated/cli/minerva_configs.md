## minerva configs

Create, inspect and delete Config revisions (environment variables for Releases and Functions)

### Options

```
  -h, --help   help for configs
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva configs create](minerva_configs_create.md)	 - Create the next immutable revision of a config
* [minerva configs delete](minerva_configs_delete.md)	 - Permanently delete a config revision and the secret values copied for it
* [minerva configs get](minerva_configs_get.md)	 - Show a config revision (non-secret data and references; never secret values)
* [minerva configs list](minerva_configs_list.md)	 - List config revisions in an Environment

