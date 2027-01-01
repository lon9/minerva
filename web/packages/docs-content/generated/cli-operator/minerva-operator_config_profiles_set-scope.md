## minerva-operator config profiles set-scope

Set the default Project / Environment used when --project / --environment are omitted

### Synopsis

Sets the default Project and Environment (names or ids) of a profile (the --profile one, else the
default profile, when none is given). A flag that is not given keeps its current value; pass an empty string to clear it.

```
minerva-operator config profiles set-scope [profile] [flags]
```

### Options

```
      --environment string   default Environment (name or id)
  -h, --help                 help for set-scope
      --project string       default Project (name or id)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva-operator config profiles](minerva-operator_config_profiles.md)	 - Manage named minerva instance profiles

