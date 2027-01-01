## minerva audit verify-archive

Verify a synced archive bucket's signed manifest chain offline

### Synopsis

Verify a local copy of the archive bucket (for example from "aws s3 sync")
against the platform's signing keys saved with "minerva audit archive-keys --pem".

It checks every manifest's signature, that no manifest was removed or reordered,
that no time range was skipped, and that every data object matches its recorded
SHA-256. It cannot detect batches dropped from the end of the chain.

```
minerva audit verify-archive [flags]
```

### Options

```
      --dir string                              directory holding the synced bucket (required)
  -h, --help                                    help for verify-archive
      --keys minerva audit archive-keys --pem   PEM file of trusted public keys, from minerva audit archive-keys --pem (required)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva audit](minerva_audit.md)	 - Query audit log events and manage retention policies

