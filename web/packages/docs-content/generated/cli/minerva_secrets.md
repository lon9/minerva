## minerva secrets

Manage secrets and their versions

### Options

```
  -h, --help   help for secrets
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva secrets access](minerva_secrets_access.md)	 - Write a secret's value to stdout, and nothing else
* [minerva secrets create](minerva_secrets_create.md)	 - Create an empty secret; add its value with `secrets versions add`
* [minerva secrets delete](minerva_secrets_delete.md)	 - Delete a secret (restorable until it is purged)
* [minerva secrets get](minerva_secrets_get.md)	 - Show a secret's metadata (never its value)
* [minerva secrets list](minerva_secrets_list.md)	 - List the Project's secrets
* [minerva secrets restore](minerva_secrets_restore.md)	 - Restore a deleted secret
* [minerva secrets update](minerva_secrets_update.md)	 - Change a secret's description
* [minerva secrets versions](minerva_secrets_versions.md)	 - Manage the versions of a secret

