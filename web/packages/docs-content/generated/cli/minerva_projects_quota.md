## minerva projects quota

Show a Project's count limits and how much of each is used

### Synopsis

Shows the per-Project limits that make a create fail (custom domains, buckets, topics,
subscriptions, databases and their total storage in GB) with how much is used and how much
remains. A service that is not enabled for the Project, or cannot be reached, is reported on
stderr and left out.

```
minerva projects quota [flags]
```

### Options

```
  -h, --help             help for quota
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva projects](minerva_projects.md)	 - Manage Projects and Environments

