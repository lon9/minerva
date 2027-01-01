## minerva-operator

minerva-operator is the CLI for minerva Platform Operators

### Options

```
  -h, --help             help for minerva-operator
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator access-requests](minerva-operator_access-requests.md)	 - Submit, withdraw, and review the platform-wide Project access request queue (ADR-0023)
* [minerva-operator ai](minerva-operator_ai.md)	 - Manage the Operator's own LLM credential
* [minerva-operator audit](minerva-operator_audit.md)	 - Read the platform audit log as an Operator
* [minerva-operator auth](minerva-operator_auth.md)	 - Manage minerva CLI authentication
* [minerva-operator bootstrap](minerva-operator_bootstrap.md)	 - Run one-shot IAM/Project bootstrap operations
* [minerva-operator catalog](minerva-operator_catalog.md)	 - Register permission keys and predefined roles in the IAM permission catalog (ADR-0029)
* [minerva-operator clusters](minerva-operator_clusters.md)	 - Inspect and manage the registered workload clusters
* [minerva-operator config](minerva-operator_config.md)	 - Manage minerva CLI configuration
* [minerva-operator databases](minerva-operator_databases.md)	 - Inspect and stop Databases across every Project
* [minerva-operator domains](minerva-operator_domains.md)	 - Handle custom domain abuse across every Project (list, force-release, blocklist)
* [minerva-operator functions](minerva-operator_functions.md)	 - Inspect Functions across every Project (read-only)
* [minerva-operator identity-providers](minerva-operator_identity-providers.md)	 - Manage the login identity providers (ADR-0120)
* [minerva-operator metering](minerva-operator_metering.md)	 - Inspect usage across Organizations and Projects, export it, and check collectors
* [minerva-operator notifications](minerva-operator_notifications.md)	 - Read, watch and send notifications as an Operator
* [minerva-operator operators](minerva-operator_operators.md)	 - Manage Platform Operators (ADR-0023)
* [minerva-operator organizations](minerva-operator_organizations.md)	 - Query Organization membership (trusted system services only)
* [minerva-operator orphaned-resources](minerva-operator_orphaned-resources.md)	 - Inspect Application Service CRDs whose Project or Environment is gone (ADR-0082)
* [minerva-operator projects](minerva-operator_projects.md)	 - Inspect Projects across the platform: state, deletions and owners
* [minerva-operator pubsub](minerva-operator_pubsub.md)	 - Manage Pub/Sub accounts across every Project
* [minerva-operator service-accounts](minerva-operator_service-accounts.md)	 - Manage internal system ServiceAccounts (ADR-0026)
* [minerva-operator system-buckets](minerva-operator_system-buckets.md)	 - Manage internal system buckets (trusted system services only, ADR-0092)
* [minerva-operator templates](minerva-operator_templates.md)	 - Manage the common manifest templates of every Project
* [minerva-operator trusted-grants](minerva-operator_trusted-grants.md)	 - RoleBinding grants reserved for trusted system services (trusted-only, ADR-0031/0098)
* [minerva-operator trusted-system-services](minerva-operator_trusted-system-services.md)	 - Manage the trusted internal system service registry (ADR-0025)
* [minerva-operator users](minerva-operator_users.md)	 - Look up users across every Organization (Operator only)
* [minerva-operator version](minerva-operator_version.md)	 - Print the minerva-operator CLI version

