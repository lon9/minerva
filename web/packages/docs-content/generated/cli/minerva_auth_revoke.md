## minerva auth revoke

Revoke the minerva CLI's saved credentials for a profile

```
minerva auth revoke [flags]
```

### Options

```
      --client-id string        CLI's public OAuth2 client id (ADR-0018) (default "minerva-cli")
  -h, --help                    help for revoke
      --profile string          profile name to revoke (default "default")
      --revocation-url string   Hydra's /oauth2/revoke endpoint
```

### Options inherited from parent commands

```
  -o, --output string   Output format: table, json, or yaml (default table)
      --verbose         show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva auth](minerva_auth.md)	 - Manage minerva CLI authentication

