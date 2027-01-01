## minerva apply

Create and update the resources a manifest declares

### Synopsis

Plan the manifest, show the plan, ask for confirmation, then apply it in dependency order.
A change to an immutable field needs --allow-replace (delete and recreate); replacing a Database, KVStore, Topic,
Subscription, Bucket or Secret also needs the resource name typed again, because its stored data is lost.
--prune also deletes the resources this manager marked that the manifest no longer declares: CustomDomains, Jobs,
Applications, Functions, Subscriptions, Topics, Databases, KVStores, Buckets and Secrets (never Configs). With --prune-environments it also
deletes Environments the manager marked that the manifest does not declare or use, and everything marked inside them;
an Environment that holds a resource the manager does not own is refused, as is one that holds any Workspace.
Deleting stored data (Subscription, Topic, Database, KVStore, Bucket, Secret) or an Environment needs the resource name typed again; --yes does not skip it.
A Secret is declared without its value; add one with `minerva secrets versions add`. A deleted Secret can be restored for 7 days.
A failure stops the run; earlier changes are kept, never rolled back. Rerun to converge.

```
minerva apply -f <manifest> [flags]
```

### Options

```
      --adopt                   also record the manager on existing resources that carry none
      --allow-replace           permit deleting and recreating a resource whose immutable field changed
      --environment string      Environment name; overrides metadata.environment
  -f, --file string             manifest file, or - for stdin (required)
      --force-prune             allow --prune to delete more than half of the resources the manager owns
  -h, --help                    help for apply
      --manager string          identifier recorded on the resources apply manages (default: one per Project)
      --project string          Project id or name; overrides metadata.project
      --prune                   also delete the resources this manager marked that the manifest no longer declares (not Environments, unless --prune-environments, or Configs)
      --prune-environments      with --prune, also delete Environments this manager marked that the manifest does not declare or use; refused while one holds resources the manager does not own
      --wait-timeout duration   how long to wait for each dependency to become ACTIVE (default 1m0s)
  -y, --yes                     skip the confirmation prompt
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva](minerva.md)	 - minerva is the CLI for the minerva PaaS control plane

