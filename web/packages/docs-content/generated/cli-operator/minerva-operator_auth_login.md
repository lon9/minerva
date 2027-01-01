## minerva-operator auth login

Authenticate the minerva CLI (Device Authorization Grant, or a ServiceAccount key)

```
minerva-operator auth login [flags]
```

### Options

```
      --client-id string             CLI's public OAuth2 client id (ADR-0018); overrides the profile's client_id (default "minerva-cli")
      --environment string           also save this Environment (name or id) as the profile's default, so --environment can be omitted afterwards
  -h, --help                         help for login
      --profile string               profile name to save credentials under; also resolves its client id and login/token URLs from config.yaml (default "default")
      --project string               also save this Project (name or id) as the profile's default, so --project can be omitted afterwards
      --service-account-key string   path to a ServiceAccount key file ({"client_id":...,"client_secret":...}), for non-interactive login
```

### Options inherited from parent commands

```
  -o, --output string   Output format: table, json, or yaml (default table)
      --verbose         show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator auth](minerva-operator_auth.md)	 - Manage minerva CLI authentication

