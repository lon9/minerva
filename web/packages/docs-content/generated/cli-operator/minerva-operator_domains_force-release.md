## minerva-operator domains force-release

Stop serving a custom domain and release its hostname

### Synopsis

Deletes the domain's routing resources and moves it to RELEASED. The reason is recorded in the audit log; the owning Project is notified that the domain was released, without the reason. Idempotent. Releasing does not stop the owner claiming the hostname again: add it to the blocklist as well when that is the intent.

```
minerva-operator domains force-release [flags]
```

### Options

```
      --domain string   custom domain ID (required)
  -h, --help            help for force-release
      --reason string   why the domain is released; goes to the audit log (required)
  -y, --yes             skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator domains](minerva-operator_domains.md)	 - Handle custom domain abuse across every Project (list, force-release, blocklist)

