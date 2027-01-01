## minerva audit

Query audit log events and manage retention policies

### Options

```
  -h, --help   help for audit
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane
* [minerva audit archive-keys](minerva_audit_archive-keys.md)	 - Show the public keys that verify a Project's archive manifests
* [minerva audit get](minerva_audit_get.md)	 - Get an audit log event
* [minerva audit list](minerva_audit_list.md)	 - List audit log events
* [minerva audit retention](minerva_audit_retention.md)	 - Manage a Project's audit log retention policy
* [minerva audit verify-archive](minerva_audit_verify-archive.md)	 - Verify a synced archive bucket's signed manifest chain offline

